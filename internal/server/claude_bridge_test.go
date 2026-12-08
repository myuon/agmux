package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myuon/agmux/internal/claudebridge"
	"github.com/myuon/agmux/internal/db"
	"github.com/myuon/agmux/internal/experimental"
	"github.com/myuon/agmux/internal/session"
)

type bridgeSessions struct {
	session.SessionService
	mu  sync.Mutex
	est map[string]session.BridgeEstimate
}

func (b *bridgeSessions) ClaudeBridgeEstimate(id string) (session.BridgeEstimate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.est[id], nil
}

func (b *bridgeSessions) set(id string, e session.BridgeEstimate) {
	b.mu.Lock()
	b.est[id] = e
	b.mu.Unlock()
}

func newBridgeTestServer(t *testing.T) (*Server, *bridgeSessions, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	sess := &bridgeSessions{est: map[string]session.BridgeEstimate{}}
	s := &Server{logger: logger, hub: NewHub(logger), sessions: sess, sqlDB: sqlDB, startTime: time.Now(), port: 4321,
		claudeBridgeAfterDelay: 20 * time.Millisecond}
	s.setupRoutes()
	return s, sess, home
}

func postBridge(s *Server, id, token, remote, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4321/api/claude-bridge/sessions/"+id+"/events", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(claudebridge.TokenHeader, token)
	}
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func getBridgeSummary(t *testing.T, s *Server) (int, map[string]json.RawMessage) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321/api/claude-bridge/summary", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	var out map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestClaudeBridge_OffDoesNothing(t *testing.T) {
	s, _, home := newBridgeTestServer(t)
	dir, vars := s.ClaudeBridgeEnv("s1")
	if dir != "" || vars != nil {
		t.Fatalf("env while off: %q %v", dir, vars)
	}
	if _, err := os.Stat(filepath.Join(home, ".agmux", "claude-bridge")); !os.IsNotExist(err) {
		t.Fatalf("claude-bridge dir created while off: %v", err)
	}
	if rec := postBridge(s, "s1", "x", "127.0.0.1:5000", `{"kind":"turn.start"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("POST while off = %d", rec.Code)
	}
	if code, _ := getBridgeSummary(t, s); code != http.StatusNotFound {
		t.Fatalf("summary while off = %d", code)
	}
}

func TestClaudeBridge_EnvWritesModAndToken(t *testing.T) {
	s, _, home := newBridgeTestServer(t)
	if err := experimental.Set(claudebridge.FeatureName, true); err != nil {
		t.Fatal(err)
	}
	dir, vars := s.ClaudeBridgeEnv("s1")
	if dir != filepath.Join(home, ".agmux", "claude-bridge", "mod") {
		t.Fatalf("mod dir = %q", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "hooks", "register.ts")); err != nil {
		t.Fatalf("mod not written: %v", err)
	}
	if vars[claudebridge.EnvURL] != "http://127.0.0.1:4321/api/claude-bridge/sessions/s1/events" {
		t.Fatalf("url = %q", vars[claudebridge.EnvURL])
	}
	if vars[claudebridge.EnvToken] == "" {
		t.Fatal("no token")
	}
	// The token is accepted by the endpoint.
	if rec := postBridge(s, "s1", vars[claudebridge.EnvToken], "127.0.0.1:5000", `{"kind":"session.start","at":1}`); rec.Code != http.StatusNoContent {
		t.Fatalf("POST with issued token = %d %s", rec.Code, rec.Body.String())
	}
}

func TestClaudeBridge_Auth(t *testing.T) {
	s, _, _ := newBridgeTestServer(t)
	if err := experimental.Set(claudebridge.FeatureName, true); err != nil {
		t.Fatal(err)
	}
	_, vars := s.ClaudeBridgeEnv("s1")
	tok := vars[claudebridge.EnvToken]
	body := `{"kind":"turn.start","at":1}`
	if rec := postBridge(s, "s1", tok, "192.168.1.5:5000", body); rec.Code != http.StatusForbidden {
		t.Fatalf("non-loopback = %d", rec.Code)
	}
	if rec := postBridge(s, "s1", "", "127.0.0.1:5000", body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token = %d", rec.Code)
	}
	if rec := postBridge(s, "s2", tok, "127.0.0.1:5000", body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("token of another session = %d", rec.Code)
	}
	if rec := postBridge(s, "s1", tok, "127.0.0.1:5000", `{"kind":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown kind = %d", rec.Code)
	}
}

func TestClaudeBridge_StoresAndCompares(t *testing.T) {
	s, sess, _ := newBridgeTestServer(t)
	if err := experimental.Set(claudebridge.FeatureName, true); err != nil {
		t.Fatal(err)
	}
	_, vars := s.ClaudeBridgeEnv("s1")
	tok := vars[claudebridge.EnvToken]

	// turn.start while agmux already says working: match.
	sess.set("s1", session.BridgeEstimate{Status: session.StatusWorking, ContextTokens: 1000, HasProcess: true})
	if rec := postBridge(s, "s1", tok, "127.0.0.1:5000",
		`{"kind":"turn.start","at":10,"turnId":"t1","context":{"tokens":1000,"window":200000,"percent":1}}`); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	// A short turn may end before the later sample: not counted for turn.start.
	sess.set("s1", session.BridgeEstimate{Status: session.StatusIdle, ContextTokens: 1200, HasProcess: true})
	time.Sleep(80 * time.Millisecond)

	// turn.complete while agmux still says working and has an older context
	// size; agmux catches up before the later sample.
	sess.set("s1", session.BridgeEstimate{Status: session.StatusWorking, ContextTokens: 1000, HasProcess: true})
	if rec := postBridge(s, "s1", tok, "127.0.0.1:5000",
		`{"kind":"turn.complete","at":20,"turnId":"t1","durationMs":1234,"isAborted":false,"reason":"answer","context":{"tokens":5000,"window":200000,"percent":3}}`); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
	sess.set("s1", session.BridgeEstimate{Status: session.StatusIdle, ContextTokens: 5000, HasProcess: true})
	time.Sleep(80 * time.Millisecond)

	// session.start without a token figure: neither status nor context compared.
	if rec := postBridge(s, "s1", tok, "127.0.0.1:5000", `{"kind":"session.start","at":5,"context":{"window":200000}}`); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	time.Sleep(80 * time.Millisecond)

	code, out := getBridgeSummary(t, s)
	if code != http.StatusOK {
		t.Fatalf("summary = %d", code)
	}
	var sessions []ClaudeBridgeSessionSummary
	if err := json.Unmarshal(out["sessions"], &sessions); err != nil || len(sessions) != 1 {
		t.Fatalf("sessions = %s (%v)", out["sessions"], err)
	}
	sm := sessions[0]
	if sm.SessionID != "s1" || sm.Events != 3 || sm.ByKind["turn.complete"] != 1 {
		t.Fatalf("summary = %+v", sm)
	}
	if sm.StatusCompared != 2 || sm.StatusMismatch != 1 || sm.StatusMismatchAfter != 0 {
		t.Fatalf("status counts = %+v", sm)
	}
	if sm.ContextCompared != 2 || sm.ContextMismatch != 1 || sm.ContextMismatchAfter != 0 {
		t.Fatalf("context counts = %+v", sm)
	}
	var recent []ClaudeBridgeEventRow
	if err := json.Unmarshal(out["recent"], &recent); err != nil || len(recent) != 3 {
		t.Fatalf("recent = %s", out["recent"])
	}
	tc := recent[1]
	if tc.Kind != "turn.complete" || tc.DurationMs == nil || *tc.DurationMs != 1234 || tc.IsAborted == nil || *tc.IsAborted ||
		tc.Reason != "answer" || tc.ModTokens == nil || *tc.ModTokens != 5000 || tc.AgmuxStatus != "working" ||
		tc.AgmuxStatusAfter == nil || *tc.AgmuxStatusAfter != "idle" || !tc.StatusMismatch || tc.StatusMismatchAfter {
		t.Fatalf("turn.complete row = %+v", tc)
	}
	if recent[2].ModTokens != nil {
		t.Fatalf("session.start tokens = %v", *recent[2].ModTokens)
	}
}

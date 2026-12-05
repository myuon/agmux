package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestEscalationStorePendingHandoff(t *testing.T) {
	es := NewEscalationStore()
	es.CreateHandoff("h1", "s1", "please finish", 10, "T1")
	es.Create("plain", "s1", "q", 10)
	es.CreateWithLoginURL("login", "s1", "q", 10, "https://example.com/login")
	es.CreateHandoff("notab", "s1", "q", 10, "")

	sess, target, err := es.PendingHandoff("h1")
	if err != nil || sess != "s1" || target != "T1" {
		t.Fatalf("PendingHandoff(h1) = %q, %q, %v", sess, target, err)
	}
	for id, want := range map[string]error{
		"":        ErrEscalationNotFound,
		"missing": ErrEscalationNotFound,
		"plain":   ErrEscalationNoHandoff,
		"login":   ErrEscalationNoHandoff,
		"notab":   ErrEscalationNoHandoff,
	} {
		if _, _, err := es.PendingHandoff(id); !errors.Is(err, want) {
			t.Errorf("PendingHandoff(%q) err = %v, want %v", id, err, want)
		}
	}

	// Answered: refused (and gone after the handler's cleanup).
	es.Respond("h1", "handoff_completed")
	if _, _, err := es.PendingHandoff("h1"); !errors.Is(err, ErrEscalationNotPending) {
		t.Fatalf("answered: err = %v", err)
	}
	es.Cleanup("h1")
	if _, _, err := es.PendingHandoff("h1"); !errors.Is(err, ErrEscalationNotFound) {
		t.Fatalf("cleaned up: err = %v", err)
	}

	// Timed out: refused.
	es.CreateHandoff("h2", "s1", "m", 10, "T1")
	es.MarkTimedOut("h2", "auto")
	if _, _, err := es.PendingHandoff("h2"); !errors.Is(err, ErrEscalationNotPending) {
		t.Fatalf("timed out: err = %v", err)
	}
}

// The handoff target never leaves the server.
func TestHandoffTargetNotSerialized(t *testing.T) {
	b, _ := json.Marshal(Escalation{ID: "h", Handoff: true, HandoffTargetID: "SECRET-TARGET"})
	if strings.Contains(string(b), "SECRET-TARGET") || !strings.Contains(string(b), `"handoff":true`) {
		t.Fatalf("json = %s", b)
	}
}

func TestRemoteBrowserWSHandoffSelection(t *testing.T) {
	rb := &fakeRB{running: true}
	es := NewEscalationStore()
	es.CreateHandoff("h-ok", "s1", "m", 10, "T1")
	es.Create("plain", "s1", "q", 10)
	es.CreateHandoff("h-done", "s1", "m", 10, "T1")
	es.Respond("h-done", "handoff_completed")
	es.CreateHandoff("h-timeout", "s1", "m", 10, "T1")
	es.MarkTimedOut("h-timeout", "auto")

	srv := httptest.NewServer(newRBHandlerWith(false, rb, es))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	dial := func(q string) int {
		hdr := http.Header{"Origin": {"http://" + host}}
		c, resp, err := websocket.DefaultDialer.Dial("ws://"+host+"/api/remote-browser/ws"+q, hdr)
		if err == nil {
			c.Close()
			return 101
		}
		return resp.StatusCode
	}

	for q, want := range map[string]int{
		"?handoff=missing":   http.StatusNotFound,
		"?handoff=plain":     http.StatusBadRequest, // belongs to no target
		"?handoff=h-done":    http.StatusGone,
		"?handoff=h-timeout": http.StatusGone,
	} {
		if got := dial(q); got != want {
			t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
	if len(rb.attached) != 0 {
		t.Fatalf("attached for a refused handoff: %v", rb.attached)
	}

	// A pending handoff attaches to the tab recorded in the escalation,
	// whatever else the client sends (the fake then reports the tab gone).
	if got := dial("?handoff=h-ok&target=OTHER&session=s2"); got != http.StatusGone {
		t.Fatalf("pending handoff = %d", got)
	}
	if len(rb.attached) != 1 || rb.attached[0] != "s1/T1" {
		t.Fatalf("attached = %v, want [s1/T1]", rb.attached)
	}
}

func TestCreateHandoffEscalation(t *testing.T) {
	env := newSecretRequestTestEnv(t)
	// Must not look like part of a timestamp ("...T12:10:00"): the broadcast is
	// searched for it below.
	const targetID = "handoff-target-id"
	rb := &fakeRB{running: true, primary: map[string]string{"s1": targetID}}
	env.s.remoteBrowser = rb

	// No agent tab: a clear error, and no escalation is created.
	rec := doJSON(t, env.s, http.MethodPost, "/api/sessions/s2/escalate", `{"id":"e0","message":"m","handoff":true}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "get_logged_in_browser") {
		t.Fatalf("no tab: %d %s", rec.Code, rec.Body)
	}
	if env.s.escalations.Get("e0") != nil {
		t.Fatal("escalation created without a tab")
	}
	for _, b := range []string{
		`{"id":"e","message":"m","handoff":true,"login_url":"https://example.com"}`,
		`{"id":"e","message":"m","handoff":true,"secret_name":"OK"}`,
	} {
		if rec := doJSON(t, env.s, http.MethodPost, "/api/sessions/s1/escalate", b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d", b, rec.Code)
		}
	}

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/s1/escalate",
			strings.NewReader(`{"id":"h1","message":"finish the form","timeout_seconds":10,"handoff":true}`))
		req.Host = "localhost:4321"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		env.s.Handler().ServeHTTP(rec, req)
		done <- rec
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, target, err := env.s.escalations.PendingHandoff("h1"); err == nil {
			if target != targetID {
				t.Fatalf("target = %s", target)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("handoff did not become pending")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if b := drainBroadcasts(env.s.hub); !strings.Contains(b, `"handoff":true`) || strings.Contains(b, targetID) {
		t.Fatalf("broadcast = %s", b)
	}
	if rec := doJSON(t, env.s, http.MethodPost, "/api/sessions/s1/escalate/respond", `{"id":"h1","response":"handoff_completed"}`); rec.Code != http.StatusOK {
		t.Fatalf("respond = %d", rec.Code)
	}
	if out := waitEscalation(t, done); out["response"] != "handoff_completed" {
		t.Fatalf("result = %v", out)
	}
}

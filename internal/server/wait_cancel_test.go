package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/myuon/agmux/internal/session"
)

// cancelStubSessions tracks a single session status the way Manager does.
type cancelStubSessions struct {
	session.SessionService
	mu     sync.Mutex
	status session.Status
}

func (c *cancelStubSessions) Get(id string) (*session.Session, error) {
	return &session.Session{ID: id, Name: "sess-" + id}, nil
}
func (c *cancelStubSessions) UpdateStatus(_ string, st session.Status) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = st
	return nil
}
func (c *cancelStubSessions) MarkWorkingIfWaitingInput(string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.status != session.StatusWaitingInput {
		return false, nil
	}
	c.status = session.StatusWorking
	return true, nil
}
func (c *cancelStubSessions) get() session.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.status
}

func newCancelTestServer(t *testing.T) (*Server, *cancelStubSessions) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	env := newSecretTestServer(t)
	stub := &cancelStubSessions{status: session.StatusWorking}
	env.s.sessions = stub
	env.s.hub = NewHub(slog.New(slog.NewTextHandler(io.Discard, nil)))
	env.s.escalations = NewEscalationStore()
	env.s.permissions = NewPermissionStore()
	return env.s, stub
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// startCancellable POSTs path with a cancellable context and returns the
// cancel func and a channel closed when the handler returns.
func startCancellable(s *Server, path string, body map[string]any) (context.CancelFunc, <-chan *httptest.ResponseRecorder) {
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(b))).WithContext(ctx)
		req.Host = "localhost:4321"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		done <- rec
	}()
	return cancel, done
}

func TestEscalationCancelResetsStatus(t *testing.T) {
	s, stub := newCancelTestServer(t)
	cancel, done := startCancellable(s, "/api/sessions/s1/escalate", map[string]any{"id": "e1", "message": "m", "timeout_seconds": 30})
	defer cancel()
	waitFor(t, "waiting_input", func() bool { return stub.get() == session.StatusWaitingInput })
	cancel()
	<-done
	if got := stub.get(); got != session.StatusWorking {
		t.Errorf("status = %s, want working", got)
	}
	if s.escalations.Get("e1") != nil {
		t.Error("escalation still in store")
	}
}

func TestEscalationCancelDoesNotOverwriteOtherStatus(t *testing.T) {
	s, stub := newCancelTestServer(t)
	cancel, done := startCancellable(s, "/api/sessions/s1/escalate", map[string]any{"id": "e1", "message": "m", "timeout_seconds": 30})
	defer cancel()
	waitFor(t, "waiting_input", func() bool { return stub.get() == session.StatusWaitingInput })
	_ = stub.UpdateStatus("s1", session.StatusIdle)
	cancel()
	<-done
	if got := stub.get(); got != session.StatusIdle {
		t.Errorf("status = %s, want idle", got)
	}
}

func TestEscalationCancelKeepsWaitingWhenOtherPending(t *testing.T) {
	s, stub := newCancelTestServer(t)
	s.permissions.Create("p0", "s1", "Bash", nil, 30)
	cancel, done := startCancellable(s, "/api/sessions/s1/escalate", map[string]any{"id": "e1", "message": "m", "timeout_seconds": 30})
	defer cancel()
	waitFor(t, "waiting_input", func() bool { return stub.get() == session.StatusWaitingInput })
	cancel()
	<-done
	if got := stub.get(); got != session.StatusWaitingInput {
		t.Errorf("status = %s, want waiting_input", got)
	}
}

func TestPermissionCancelResetsStatus(t *testing.T) {
	s, stub := newCancelTestServer(t)
	cancel, done := startCancellable(s, "/api/sessions/s1/permission", map[string]any{"id": "p1", "tool_name": "Bash", "input": map[string]any{}, "timeout_seconds": 30})
	defer cancel()
	waitFor(t, "waiting_input", func() bool { return stub.get() == session.StatusWaitingInput })
	cancel()
	<-done
	if got := stub.get(); got != session.StatusWorking {
		t.Errorf("status = %s, want working", got)
	}
	if s.permissions.GetBySession("s1") != nil {
		t.Error("permission still in store")
	}
}

func TestPermissionCancelDoesNotOverwriteOtherStatus(t *testing.T) {
	s, stub := newCancelTestServer(t)
	cancel, done := startCancellable(s, "/api/sessions/s1/permission", map[string]any{"id": "p1", "tool_name": "Bash", "input": map[string]any{}, "timeout_seconds": 30})
	defer cancel()
	waitFor(t, "waiting_input", func() bool { return stub.get() == session.StatusWaitingInput })
	_ = stub.UpdateStatus("s1", session.StatusIdle)
	cancel()
	<-done
	if got := stub.get(); got != session.StatusIdle {
		t.Errorf("status = %s, want idle", got)
	}
}

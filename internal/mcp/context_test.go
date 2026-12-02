package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// When the MCP request's context is cancelled (the CLI abandoned the tool
// call), the blocking escalate API request must be cancelled as well so the
// server can clean up the pending escalation.
func TestHandleJSONRPCContext_CancelPropagatesToEscalate(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Like the real handler, consume the body; the server only notices a
		// closed connection once the body has been read.
		_, _ = io.ReadAll(r.Body)
		close(started)
		select {
		case <-r.Context().Done():
			close(cancelled)
		case <-time.After(5 * time.Second):
		}
	}))
	defer backend.Close()

	s := NewServerForHTTP("sess-1", backend.URL)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan []byte)
	go func() {
		done <- s.HandleJSONRPCContext(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"escalate","arguments":{"message":"q"}}}`))
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("escalate request did not reach the backend")
	}
	cancel()

	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("backend request was not cancelled after the MCP context was cancelled")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("HandleJSONRPCContext did not return after cancellation")
	}
}

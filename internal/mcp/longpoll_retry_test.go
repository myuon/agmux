package mcp

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fastRetry(t *testing.T, window time.Duration) {
	oldW, oldMin, oldMax := longPollRetryWindow, longPollRetryMinBackoff, longPollRetryMaxBackoff
	longPollRetryWindow, longPollRetryMinBackoff, longPollRetryMaxBackoff = window, time.Millisecond, 2*time.Millisecond
	t.Cleanup(func() { longPollRetryWindow, longPollRetryMinBackoff, longPollRetryMaxBackoff = oldW, oldMin, oldMax })
}

func flakyBackend(calls *int32, failFirst int32, okBody string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(calls, 1)
		w.Header().Set("Content-Type", "application/json")
		if n <= failFirst {
			w.WriteHeader(http.StatusGatewayTimeout)
			w.Write([]byte(`{"error":"request cancelled"}`))
			return
		}
		w.Write([]byte(okBody))
	}))
}

func TestPermissionPromptRetriesOn504(t *testing.T) {
	fastRetry(t, 5*time.Second)
	var calls int32
	backend := flakyBackend(&calls, 1, `{"response":"allow","timed_out":false}`)
	defer backend.Close()
	s := NewServerForHTTP("sess-1", backend.URL)
	resp, timedOut, err := s.apiPermissionPrompt("sess-1", "Bash", []byte(`{"command":"ls"}`), "tu1")
	if err != nil || resp != "allow" || timedOut {
		t.Fatalf("got %q %v %v", resp, timedOut, err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestPermissionPromptGivesUpAfterWindow(t *testing.T) {
	fastRetry(t, 30*time.Millisecond)
	var calls int32
	backend := flakyBackend(&calls, 1<<30, ``)
	defer backend.Close()
	s := NewServerForHTTP("sess-1", backend.URL)
	_, _, err := s.apiPermissionPrompt("sess-1", "Bash", []byte(`{}`), "tu1")
	if err == nil {
		t.Fatal("expected error")
	}
	if calls < 2 {
		t.Fatalf("calls = %d, want >= 2", calls)
	}
}

func TestPermissionPromptRetriesOnConnectionError(t *testing.T) {
	fastRetry(t, 5*time.Second)
	var calls int32
	backend := flakyBackend(&calls, 0, `{"response":"deny","timed_out":false}`)
	url := backend.URL
	backend.Close() // connection refused until restarted
	s := NewServerForHTTP("sess-1", url)
	go func() {
		time.Sleep(20 * time.Millisecond)
		l, err := net.Listen("tcp", strings.TrimPrefix(url, "http://"))
		if err != nil {
			return
		}
		srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.Write([]byte(`{"response":"deny","timed_out":false}`))
		})}}
		srv.Start()
		t.Cleanup(srv.Close)
	}()
	resp, _, err := s.apiPermissionPrompt("sess-1", "Bash", []byte(`{}`), "tu1")
	if err != nil || resp != "deny" {
		t.Fatalf("got %q %v", resp, err)
	}
}

func TestPermissionPromptNon504ErrorNotRetried(t *testing.T) {
	fastRetry(t, 5*time.Second)
	var calls int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer backend.Close()
	s := NewServerForHTTP("sess-1", backend.URL)
	if _, _, err := s.apiPermissionPrompt("sess-1", "Bash", []byte(`{}`), "tu1"); err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

func TestEscalateRetriesOn504(t *testing.T) {
	fastRetry(t, 5*time.Second)
	var calls int32
	backend := flakyBackend(&calls, 1, `{"response":"ok","timed_out":false}`)
	defer backend.Close()
	s := NewServerForHTTP("sess-1", backend.URL)
	resp, _, err := s.apiEscalate("sess-1", "help", 60, "")
	if err != nil || resp != "ok" {
		t.Fatalf("got %q %v", resp, err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestEscalateGivesUpAfterWindow(t *testing.T) {
	fastRetry(t, 30*time.Millisecond)
	var calls int32
	backend := flakyBackend(&calls, 1<<30, ``)
	defer backend.Close()
	s := NewServerForHTTP("sess-1", backend.URL)
	if _, _, err := s.apiEscalate("sess-1", "help", 60, ""); err == nil {
		t.Fatal("expected error")
	}
}

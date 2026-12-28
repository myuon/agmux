package server

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/myuon/agmux/internal/session"
)

type sendSessions struct {
	session.SessionService
	sent []string
}

func (f *sendSessions) SendKeysWithImages(id, text string, images []session.ImageData) error {
	if id == "missing" {
		return fmt.Errorf("%w: %s", session.ErrSessionNotFound, id)
	}
	if id == "boom" {
		return fmt.Errorf("boom")
	}
	if id == "large" {
		return fmt.Errorf("%w: 10.1MB", session.ErrMessageTooLarge)
	}
	f.sent = append(f.sent, id)
	return nil
}

func (f *sendSessions) UpdateStatus(id string, status session.Status) error { return nil }

func TestSendToSessionEndpointStatus(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := &sendSessions{}
	s := &Server{sessions: svc, logger: logger, hub: NewHub(logger)}
	r := chi.NewRouter()
	r.Post("/api/sessions/{id}/send", s.sendToSession)

	for _, tc := range []struct {
		id   string
		want int
	}{{"s1", http.StatusOK}, {"missing", http.StatusNotFound}, {"large", http.StatusRequestEntityTooLarge}, {"boom", http.StatusInternalServerError}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", "/api/sessions/"+tc.id+"/send", strings.NewReader(`{"text":"hi"}`)))
		if w.Code != tc.want {
			t.Errorf("%s: got %d want %d (%s)", tc.id, w.Code, tc.want, w.Body.String())
		}
	}
	if len(svc.sent) != 1 || svc.sent[0] != "s1" {
		t.Fatalf("sent = %v", svc.sent)
	}
}

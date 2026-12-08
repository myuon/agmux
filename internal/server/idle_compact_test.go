package server

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/myuon/agmux/internal/config"
	"github.com/myuon/agmux/internal/session"
)

type fakeIdleCompactSessions struct {
	session.SessionService
	cands []session.IdleCompactCandidate
	sent  []string
}

func (f *fakeIdleCompactSessions) IdleCompactCandidates() ([]session.IdleCompactCandidate, error) {
	return f.cands, nil
}

func (f *fakeIdleCompactSessions) SendIdleCompact(id string, _ int64, _ time.Duration) error {
	f.sent = append(f.sent, id)
	return nil
}

var idleCompactTestCfg = config.IdleCompactConfig{}.Effective()

func idleCandidate(id string, now time.Time) session.IdleCompactCandidate {
	return session.IdleCompactCandidate{
		ID:                  id,
		Provider:            session.ProviderClaude,
		Type:                session.TypeWorker,
		Status:              session.StatusIdle,
		Alive:               true,
		ContextTokens:       300000,
		LastTurnCompletedAt: now.Add(-20 * time.Minute),
	}
}

func TestIdleCompactConfigDefaults(t *testing.T) {
	c := idleCompactTestCfg
	if c.MinContextTokens != 250000 || c.MinIdleMinutes != 15 || c.MaxIdleMinutes != 50 || c.UserAbsentMinutes != 15 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	custom := config.IdleCompactConfig{MinContextTokens: 100000, MaxIdleMinutes: 40}.Effective()
	if custom.MinContextTokens != 100000 || custom.MaxIdleMinutes != 40 || custom.MinIdleMinutes != 15 {
		t.Fatalf("custom values not kept: %+v", custom)
	}
}

func TestIdleCompactEligible(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name   string
		modify func(c *session.IdleCompactCandidate)
		want   bool
	}{
		{"eligible", func(c *session.IdleCompactCandidate) {}, true},
		{"codex", func(c *session.IdleCompactCandidate) { c.Provider = session.ProviderCodex }, false},
		{"one-shot", func(c *session.IdleCompactCandidate) { c.OneShot = true }, false},
		{"dead process", func(c *session.IdleCompactCandidate) { c.Alive = false }, false},
		{"external", func(c *session.IdleCompactCandidate) { c.Type = session.TypeExternal }, false},
		{"working", func(c *session.IdleCompactCandidate) { c.Status = session.StatusWorking }, false},
		{"waiting input", func(c *session.IdleCompactCandidate) { c.Status = session.StatusWaitingInput }, false},
		{"background tasks", func(c *session.IdleCompactCandidate) { c.RunningTasks = 1 }, false},
		{"small context", func(c *session.IdleCompactCandidate) { c.ContextTokens = 249999 }, false},
		{"exactly at threshold", func(c *session.IdleCompactCandidate) { c.ContextTokens = 250000 }, true},
		{"unknown context", func(c *session.IdleCompactCandidate) { c.ContextTokens = 0 }, false},
		{"never completed a turn", func(c *session.IdleCompactCandidate) { c.LastTurnCompletedAt = time.Time{} }, false},
		{"turn ended 14m ago", func(c *session.IdleCompactCandidate) { c.LastTurnCompletedAt = now.Add(-14 * time.Minute) }, false},
		{"turn ended 15m ago", func(c *session.IdleCompactCandidate) { c.LastTurnCompletedAt = now.Add(-15 * time.Minute) }, true},
		{"turn ended 49m ago", func(c *session.IdleCompactCandidate) { c.LastTurnCompletedAt = now.Add(-49 * time.Minute) }, true},
		{"turn ended 50m ago (cache likely expired)", func(c *session.IdleCompactCandidate) { c.LastTurnCompletedAt = now.Add(-50 * time.Minute) }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := idleCandidate("a", now)
			tc.modify(&c)
			if got, reason := idleCompactEligible(c, idleCompactTestCfg, now); got != tc.want {
				t.Fatalf("got %v (%s), want %v", got, reason, tc.want)
			}
		})
	}
}

func newIdleCompactTestServer(f *fakeIdleCompactSessions, lastHuman time.Time) *Server {
	s := &Server{
		sessions:    f,
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		permissions: NewPermissionStore(),
		escalations: NewEscalationStore(),
	}
	s.idleCompact.lastHumanSend = lastHuman
	return s
}

func TestIdleCompactScan_UserPresentSkips(t *testing.T) {
	now := time.Now()
	f := &fakeIdleCompactSessions{cands: []session.IdleCompactCandidate{idleCandidate("a", now)}}
	s := newIdleCompactTestServer(f, now.Add(-14*time.Minute))
	s.idleCompactScan(now, idleCompactTestCfg)
	if len(f.sent) != 0 {
		t.Fatalf("sent %v while the user is present", f.sent)
	}
}

func TestIdleCompactScan_SendsOnceUntilBelowThreshold(t *testing.T) {
	now := time.Now()
	f := &fakeIdleCompactSessions{cands: []session.IdleCompactCandidate{idleCandidate("a", now)}}
	s := newIdleCompactTestServer(f, now.Add(-16*time.Minute))

	s.idleCompactScan(now, idleCompactTestCfg)
	if len(f.sent) != 1 || f.sent[0] != "a" {
		t.Fatalf("sent = %v, want [a]", f.sent)
	}
	// Still above the threshold (compaction not seen yet): not sent again.
	s.idleCompactScan(now.Add(2*time.Minute), idleCompactTestCfg)
	if len(f.sent) != 1 {
		t.Fatalf("sent again before the context dropped: %v", f.sent)
	}
	// Compacted: below the threshold, so it is forgotten...
	f.cands[0].ContextTokens = 9000
	s.idleCompactScan(now.Add(4*time.Minute), idleCompactTestCfg)
	if len(f.sent) != 1 {
		t.Fatalf("sent while below the threshold: %v", f.sent)
	}
	// ...and sent again once it grows past the threshold.
	f.cands[0].ContextTokens = 260000
	s.idleCompactScan(now.Add(6*time.Minute), idleCompactTestCfg)
	if len(f.sent) != 2 {
		t.Fatalf("sent = %v, want a second send", f.sent)
	}
}

func TestIdleCompactScan_PendingPromptsSkip(t *testing.T) {
	now := time.Now()
	f := &fakeIdleCompactSessions{cands: []session.IdleCompactCandidate{idleCandidate("perm", now), idleCandidate("esc", now)}}
	s := newIdleCompactTestServer(f, now.Add(-time.Hour))
	s.permissions.Create("p1", "perm", "Bash", nil, 60)
	s.escalations.Create("e1", "esc", "help", 60)
	s.idleCompactScan(now, idleCompactTestCfg)
	if len(f.sent) != 0 {
		t.Fatalf("sent %v to sessions waiting for a permission / escalation", f.sent)
	}
}

// Only Web UI sends (marked with X-Agmux-Client: web) count as human activity;
// `agmux session send` (plain Go HTTP client) does not.
func TestNoteHumanSend(t *testing.T) {
	start := time.Now().Add(-time.Hour)
	s := newIdleCompactTestServer(&fakeIdleCompactSessions{}, start)

	cli := httptest.NewRequest("POST", "/api/sessions/a/send", nil)
	s.noteHumanSend(cli)
	if !s.idleCompact.lastHumanSend.Equal(start) {
		t.Fatal("a send without the web header must not count as human activity")
	}

	web := httptest.NewRequest("POST", "/api/sessions/a/send", nil)
	web.Header.Set(clientHeader, clientWeb)
	s.noteHumanSend(web)
	if time.Since(s.idleCompact.lastHumanSend) > time.Minute {
		t.Fatal("a Web UI send should count as human activity")
	}
}

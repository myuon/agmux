package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/myuon/agmux/internal/config"
	"github.com/myuon/agmux/internal/experimental"
	"github.com/myuon/agmux/internal/session"
)

// Idle compaction (experimental "idle_compact", #1007).
//
// While no human is using agmux, Claude sessions whose context has grown large
// are sent /compact while their prompt cache (1h TTL) is still warm, so the
// next human turn neither reads nor rewrites the whole context.
//
// "No human" means no message was sent from the Web UI to any session for
// UserAbsentMinutes. The Web UI marks its sends with the clientHeader header;
// `agmux session send` (another agent, the CLI), Automation runs, MCP tools and
// agmux's own notices either do not go through the HTTP send endpoint or do not
// carry the header, so they do not count as human activity.

const (
	// clientHeader / clientWeb mark a request sent by the Web UI.
	clientHeader = "X-Agmux-Client"
	clientWeb    = "web"

	// idleCompactTick is how often the loop evaluates the sessions.
	idleCompactTick = 2 * time.Minute
)

// idleCompactSessions is implemented by *session.Manager. It is checked with a
// type assertion so SessionService test doubles need not implement it.
type idleCompactSessions interface {
	IdleCompactCandidates() ([]session.IdleCompactCandidate, error)
	SendIdleCompact(id string, contextTokens int64, idleFor time.Duration) error
}

type idleCompactState struct {
	mu sync.Mutex
	// lastHumanSend is when a human last sent a message from the Web UI. It
	// starts at server start, so a restart counts as recent activity.
	lastHumanSend time.Time
	// sent holds sessions compacted by the loop. Such a session is not sent
	// again until its context is seen below the threshold (i.e. compacted)
	// and then grows past it again.
	sent map[string]bool
}

// noteHumanSend records human activity when r comes from the Web UI.
func (s *Server) noteHumanSend(r *http.Request) {
	if r.Header.Get(clientHeader) != clientWeb {
		return
	}
	s.idleCompact.mu.Lock()
	s.idleCompact.lastHumanSend = time.Now()
	s.idleCompact.mu.Unlock()
}

func (s *Server) initIdleCompact() {
	s.idleCompact.mu.Lock()
	s.idleCompact.lastHumanSend = time.Now()
	s.idleCompact.mu.Unlock()
	go s.idleCompactLoop(context.Background())
}

func (s *Server) idleCompactLoop(ctx context.Context) {
	t := time.NewTicker(idleCompactTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if experimental.Enabled(session.IdleCompactFeature) {
				s.idleCompactScan(time.Now(), loadIdleCompactConfig())
			}
		}
	}
}

func loadIdleCompactConfig() config.IdleCompactConfig {
	cfg, err := config.Load()
	if err != nil {
		return config.IdleCompactConfig{}.Effective()
	}
	return cfg.IdleCompact.Effective()
}

// idleCompactEligible reports whether c should be compacted now, judged on the
// session alone (user absence and pending prompts are checked by the caller).
// reason explains a refusal, for debug logs and tests.
func idleCompactEligible(c session.IdleCompactCandidate, cfg config.IdleCompactConfig, now time.Time) (bool, string) {
	switch {
	case c.Provider != session.ProviderClaude:
		return false, "not claude"
	case c.OneShot:
		return false, "one-shot provider"
	case !c.Alive:
		return false, "process not alive"
	case c.Type == session.TypeExternal:
		return false, "external session"
	case c.Status != session.StatusIdle:
		return false, "status " + string(c.Status)
	case c.RunningTasks > 0:
		return false, "background tasks running"
	case c.ContextTokens < cfg.MinContextTokens:
		return false, "context below threshold"
	case c.LastTurnCompletedAt.IsZero():
		return false, "no completed turn"
	}
	idle := now.Sub(c.LastTurnCompletedAt)
	if idle < time.Duration(cfg.MinIdleMinutes)*time.Minute {
		return false, "turn ended too recently"
	}
	if idle >= time.Duration(cfg.MaxIdleMinutes)*time.Minute {
		return false, "prompt cache likely expired"
	}
	return true, ""
}

// idleCompactScan runs one evaluation. Callers check the experimental flag.
func (s *Server) idleCompactScan(now time.Time, cfg config.IdleCompactConfig) {
	ics, ok := s.sessions.(idleCompactSessions)
	if !ok {
		return
	}
	s.idleCompact.mu.Lock()
	lastHuman := s.idleCompact.lastHumanSend
	s.idleCompact.mu.Unlock()
	if now.Sub(lastHuman) < time.Duration(cfg.UserAbsentMinutes)*time.Minute {
		return
	}

	cands, err := ics.IdleCompactCandidates()
	if err != nil {
		s.logger.Warn("idle compact: failed to list sessions", "error", err)
		return
	}
	for _, c := range cands {
		s.idleCompact.mu.Lock()
		if s.idleCompact.sent[c.ID] {
			if c.ContextTokens > 0 && c.ContextTokens < cfg.MinContextTokens {
				delete(s.idleCompact.sent, c.ID)
			}
			s.idleCompact.mu.Unlock()
			continue
		}
		s.idleCompact.mu.Unlock()

		if ok, _ := idleCompactEligible(c, cfg, now); !ok {
			continue
		}
		if s.permissions != nil && s.permissions.GetBySession(c.ID) != nil {
			continue
		}
		if s.escalations != nil && s.escalations.GetBySession(c.ID) != nil {
			continue
		}

		idleFor := now.Sub(c.LastTurnCompletedAt)
		if err := ics.SendIdleCompact(c.ID, c.ContextTokens, idleFor); err != nil {
			s.logger.Warn("idle compact: failed to send /compact", "sessionId", c.ID, "error", err)
			continue
		}
		s.idleCompact.mu.Lock()
		if s.idleCompact.sent == nil {
			s.idleCompact.sent = map[string]bool{}
		}
		s.idleCompact.sent[c.ID] = true
		s.idleCompact.mu.Unlock()
		s.logger.Info("idle compact: sent /compact",
			"sessionId", c.ID,
			"sessionName", c.Name,
			"contextTokens", c.ContextTokens,
			"idleMinutes", int(idleFor.Minutes()),
			"userAbsentMinutes", int(now.Sub(lastHuman).Minutes()),
		)
	}
}

package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/myuon/agmux/internal/claudebridge"
	"github.com/myuon/agmux/internal/db"
	"github.com/myuon/agmux/internal/experimental"
	"github.com/myuon/agmux/internal/session"
)

// Experimental claude_bridge (#1016): a Claude CLI mod reports session/turn
// lifecycle and the live context size; agmux stores each event next to its own
// stream-based estimate so the two can be compared. Nothing here changes how
// status or context is displayed or decided.

// claudeBridgeAfterDelay is how long after an event the estimate is sampled
// again (agmux sees the stream's result line around the same moment the mod
// reports turn.complete, so a mismatch at receipt may only be lag).
const claudeBridgeAfterDelay = 3 * time.Second

// claudeBridgeEstimator is implemented by *session.Manager.
type claudeBridgeEstimator interface {
	ClaudeBridgeEstimate(id string) (session.BridgeEstimate, error)
}

func claudeBridgeEnabled() bool { return experimental.Enabled(claudebridge.FeatureName) }

func (s *Server) claudeBridgeSecret() ([]byte, error) {
	dir, err := db.AgmuxDir()
	if err != nil {
		return nil, err
	}
	return claudebridge.LoadOrCreateSecret(filepath.Join(claudebridge.BaseDir(dir), "secret"))
}

// ClaudeBridgeEnv is the session.ClaudeBridgeEnvSource: while claude_bridge
// is on, it writes the mod out and returns its folder with the URL and token
// for sessionID. While off (or on any error) it returns nothing.
func (s *Server) ClaudeBridgeEnv(sessionID string) (string, map[string]string) {
	if !claudeBridgeEnabled() || s.port <= 0 {
		return "", nil
	}
	agmuxDir, err := db.AgmuxDir()
	if err != nil {
		s.logger.Warn("claude_bridge: agmux dir unavailable", "error", err)
		return "", nil
	}
	modDir := claudebridge.ModDir(agmuxDir)
	if err := claudebridge.EnsureMod(modDir); err != nil {
		s.logger.Warn("claude_bridge: write mod failed", "dir", modDir, "error", err)
		return "", nil
	}
	secret, err := s.claudeBridgeSecret()
	if err != nil {
		s.logger.Warn("claude_bridge: secret unavailable", "error", err)
		return "", nil
	}
	return modDir, map[string]string{
		claudebridge.EnvURL:   claudebridge.EventURL(s.port, sessionID),
		claudebridge.EnvToken: claudebridge.Token(secret, sessionID),
	}
}

// claudeBridgeEvent is the body the mod posts.
type claudeBridgeEvent struct {
	Kind    string `json:"kind"`
	At      int64  `json:"at"`
	TurnID  string `json:"turnId"`
	Context *struct {
		Tokens  *int64 `json:"tokens"`
		Window  *int64 `json:"window"`
		Percent *int64 `json:"percent"`
		Error   string `json:"error"`
	} `json:"context"`
	DurationMs *int64 `json:"durationMs"`
	IsAborted  *bool  `json:"isAborted"`
	Reason     string `json:"reason"`
}

var claudeBridgeKinds = map[string]bool{"session.start": true, "turn.start": true, "turn.complete": true}

// receiveClaudeBridgeEvent handles POST /api/claude-bridge/sessions/{id}/events.
// Only loopback peers with the session's token may write: the API has no
// other authentication, and tunnelled traffic (cloudflared) is loopback too,
// so the token is what keeps outside writers out.
func (s *Server) receiveClaudeBridgeEvent(w http.ResponseWriter, r *http.Request) {
	if !claudeBridgeEnabled() || s.sqlDB == nil {
		writeError(w, http.StatusNotFound, "claude_bridge is disabled")
		return
	}
	if !isLoopbackRemote(r) {
		writeError(w, http.StatusForbidden, "claude_bridge accepts events from localhost only")
		return
	}
	id := chi.URLParam(r, "id")
	secret, err := s.claudeBridgeSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "bridge secret unavailable")
		return
	}
	if !claudebridge.ValidToken(secret, id, r.Header.Get(claudebridge.TokenHeader)) {
		writeError(w, http.StatusUnauthorized, "invalid bridge token")
		return
	}
	var ev claudeBridgeEvent
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&ev); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !claudeBridgeKinds[ev.Kind] {
		writeError(w, http.StatusBadRequest, "unknown kind: "+ev.Kind)
		return
	}
	est := s.claudeBridgeEstimate(id)
	now := time.Now()

	var tokens, window, percent, duration, aborted sql.NullInt64
	ctxErr := ""
	if c := ev.Context; c != nil {
		if c.Tokens != nil {
			tokens = sql.NullInt64{Int64: *c.Tokens, Valid: true}
		}
		if c.Window != nil {
			window = sql.NullInt64{Int64: *c.Window, Valid: true}
		}
		if c.Percent != nil {
			percent = sql.NullInt64{Int64: *c.Percent, Valid: true}
		}
		ctxErr = c.Error
	}
	if ev.DurationMs != nil {
		duration = sql.NullInt64{Int64: *ev.DurationMs, Valid: true}
	}
	if ev.IsAborted != nil {
		aborted = sql.NullInt64{Valid: true}
		if *ev.IsAborted {
			aborted.Int64 = 1
		}
	}
	res, err := s.sqlDB.Exec(`INSERT INTO claude_bridge_events
		(session_id, kind, turn_id, mod_at, received_at, mod_tokens, mod_window, mod_percent, mod_context_error,
		 duration_ms, is_aborted, reason, agmux_status, agmux_context_tokens, agmux_has_process)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, ev.Kind, ev.TurnID, ev.At, now.UnixMilli(), tokens, window, percent, ctxErr,
		duration, aborted, ev.Reason, string(est.Status), est.ContextTokens, boolInt(est.HasProcess))
	if err != nil {
		s.logger.Warn("claude_bridge: store event failed", "sessionId", id, "error", err)
		writeError(w, http.StatusInternalServerError, "store event failed")
		return
	}
	rowID, _ := res.LastInsertId()
	delay := s.claudeBridgeAfterDelay
	if delay <= 0 {
		delay = claudeBridgeAfterDelay
	}
	time.AfterFunc(delay, func() {
		after := s.claudeBridgeEstimate(id)
		if _, err := s.sqlDB.Exec(`UPDATE claude_bridge_events SET agmux_status_after = ?, agmux_context_tokens_after = ? WHERE id = ?`,
			string(after.Status), after.ContextTokens, rowID); err != nil {
			s.logger.Debug("claude_bridge: store later estimate failed", "sessionId", id, "error", err)
		}
	})
	w.WriteHeader(http.StatusNoContent)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Server) claudeBridgeEstimate(id string) session.BridgeEstimate {
	if e, ok := s.sessions.(claudeBridgeEstimator); ok {
		if est, err := e.ClaudeBridgeEstimate(id); err == nil {
			return est
		}
	}
	return session.BridgeEstimate{}
}

// ClaudeBridgeEventRow is one stored event as returned by the summary API.
type ClaudeBridgeEventRow struct {
	ID                      int64   `json:"id"`
	SessionID               string  `json:"sessionId"`
	Kind                    string  `json:"kind"`
	TurnID                  string  `json:"turnId,omitempty"`
	ModAt                   int64   `json:"modAt"`
	ReceivedAt              int64   `json:"receivedAt"`
	ModTokens               *int64  `json:"modTokens"`
	ModWindow               *int64  `json:"modWindow"`
	ModPercent              *int64  `json:"modPercent"`
	ModContextError         string  `json:"modContextError,omitempty"`
	DurationMs              *int64  `json:"durationMs,omitempty"`
	IsAborted               *bool   `json:"isAborted,omitempty"`
	Reason                  string  `json:"reason,omitempty"`
	AgmuxStatus             string  `json:"agmuxStatus"`
	AgmuxContextTokens      int64   `json:"agmuxContextTokens"`
	AgmuxHasProcess         bool    `json:"agmuxHasProcess"`
	AgmuxStatusAfter        *string `json:"agmuxStatusAfter"`
	AgmuxContextTokensAfter *int64  `json:"agmuxContextTokensAfter"`
	// StatusMismatch / ContextMismatch are judged at receipt; *After on the
	// later sample, for turn.complete only (false until it is taken).
	StatusMismatch       bool `json:"statusMismatch"`
	StatusMismatchAfter  bool `json:"statusMismatchAfter"`
	ContextMismatch      bool `json:"contextMismatch"`
	ContextMismatchAfter bool `json:"contextMismatchAfter"`
}

// ClaudeBridgeSessionSummary aggregates one session's events.
type ClaudeBridgeSessionSummary struct {
	SessionID string         `json:"sessionId"`
	Events    int            `json:"events"`
	ByKind    map[string]int `json:"byKind"`
	// StatusCompared counts turn.start / turn.complete events (the kinds with
	// an expected status: working / idle).
	StatusCompared int `json:"statusCompared"`
	StatusMismatch int `json:"statusMismatch"`
	// *MismatchAfter count turn.complete events whose later sample differs.
	StatusMismatchAfter int `json:"statusMismatchAfter"`
	// ContextCompared counts events where the mod had a token figure.
	ContextCompared      int   `json:"contextCompared"`
	ContextMismatch      int   `json:"contextMismatch"`
	ContextMismatchAfter int   `json:"contextMismatchAfter"`
	FirstAt              int64 `json:"firstAt"`
	LastAt               int64 `json:"lastAt"`
}

// expectedBridgeStatus is the status agmux should show at an event of kind,
// or "" when the kind implies none.
func expectedBridgeStatus(kind string) session.Status {
	switch kind {
	case "turn.start":
		return session.StatusWorking
	case "turn.complete":
		return session.StatusIdle
	}
	return ""
}

// judgedAfter reports whether the later sample of kind is compared: only at
// turn.complete is the state expected to stay put (idle, same context) for a
// few seconds; after turn.start a short turn may already have ended.
func judgedAfter(kind string) bool { return kind == "turn.complete" }

func (e *ClaudeBridgeEventRow) judge() {
	after := judgedAfter(e.Kind)
	if want := expectedBridgeStatus(e.Kind); want != "" {
		e.StatusMismatch = e.AgmuxStatus != string(want)
		e.StatusMismatchAfter = after && e.AgmuxStatusAfter != nil && *e.AgmuxStatusAfter != string(want)
	}
	if e.ModTokens != nil {
		e.ContextMismatch = e.AgmuxContextTokens != *e.ModTokens
		e.ContextMismatchAfter = after && e.AgmuxContextTokensAfter != nil && *e.AgmuxContextTokensAfter != *e.ModTokens
	}
}

// claudeBridgeSummary handles GET /api/claude-bridge/summary: per-session
// counts and mismatches since `since` (Unix ms, default 7 days ago), plus the
// latest `limit` events (default 50). `session` restricts to one session.
func (s *Server) claudeBridgeSummary(w http.ResponseWriter, r *http.Request) {
	if !claudeBridgeEnabled() || s.sqlDB == nil {
		writeError(w, http.StatusNotFound, "claude_bridge is disabled")
		return
	}
	q := r.URL.Query()
	since, err := strconv.ParseInt(q.Get("since"), 10, 64)
	if err != nil || since <= 0 {
		since = time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = 50
	}
	query := `SELECT id, session_id, kind, turn_id, mod_at, received_at, mod_tokens, mod_window, mod_percent,
		mod_context_error, duration_ms, is_aborted, reason, agmux_status, agmux_context_tokens, agmux_has_process,
		agmux_status_after, agmux_context_tokens_after
		FROM claude_bridge_events WHERE received_at >= ?`
	args := []any{since}
	if sid := q.Get("session"); sid != "" {
		query += ` AND session_id = ?`
		args = append(args, sid)
	}
	query += ` ORDER BY id`
	rows, err := s.sqlDB.Query(query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	var events []ClaudeBridgeEventRow
	for rows.Next() {
		var e ClaudeBridgeEventRow
		var tokens, window, percent, duration, aborted, tokensAfter sql.NullInt64
		var statusAfter sql.NullString
		var hasProc int
		if err := rows.Scan(&e.ID, &e.SessionID, &e.Kind, &e.TurnID, &e.ModAt, &e.ReceivedAt, &tokens, &window, &percent,
			&e.ModContextError, &duration, &aborted, &e.Reason, &e.AgmuxStatus, &e.AgmuxContextTokens, &hasProc,
			&statusAfter, &tokensAfter); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		e.ModTokens = nullInt(tokens)
		e.ModWindow = nullInt(window)
		e.ModPercent = nullInt(percent)
		e.DurationMs = nullInt(duration)
		e.AgmuxContextTokensAfter = nullInt(tokensAfter)
		if aborted.Valid {
			b := aborted.Int64 != 0
			e.IsAborted = &b
		}
		if statusAfter.Valid {
			v := statusAfter.String
			e.AgmuxStatusAfter = &v
		}
		e.AgmuxHasProcess = hasProc != 0
		e.judge()
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sums := map[string]*ClaudeBridgeSessionSummary{}
	total := ClaudeBridgeSessionSummary{SessionID: "*", ByKind: map[string]int{}}
	for _, e := range events {
		sm := sums[e.SessionID]
		if sm == nil {
			sm = &ClaudeBridgeSessionSummary{SessionID: e.SessionID, ByKind: map[string]int{}, FirstAt: e.ReceivedAt}
			sums[e.SessionID] = sm
		}
		for _, x := range []*ClaudeBridgeSessionSummary{sm, &total} {
			x.add(e)
		}
	}
	list := make([]ClaudeBridgeSessionSummary, 0, len(sums))
	for _, sm := range sums {
		list = append(list, *sm)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].LastAt > list[j].LastAt })
	recent := events
	if len(recent) > limit {
		recent = recent[len(recent)-limit:]
	}
	if recent == nil {
		recent = []ClaudeBridgeEventRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"since":    since,
		"total":    total,
		"sessions": list,
		"recent":   recent,
	})
}

func (x *ClaudeBridgeSessionSummary) add(e ClaudeBridgeEventRow) {
	x.Events++
	x.ByKind[e.Kind]++
	if x.FirstAt == 0 || e.ReceivedAt < x.FirstAt {
		x.FirstAt = e.ReceivedAt
	}
	if e.ReceivedAt > x.LastAt {
		x.LastAt = e.ReceivedAt
	}
	if expectedBridgeStatus(e.Kind) != "" {
		x.StatusCompared++
		if e.StatusMismatch {
			x.StatusMismatch++
		}
		if e.StatusMismatchAfter {
			x.StatusMismatchAfter++
		}
	}
	if e.ModTokens != nil {
		x.ContextCompared++
		if e.ContextMismatch {
			x.ContextMismatch++
		}
		if e.ContextMismatchAfter {
			x.ContextMismatchAfter++
		}
	}
}

func nullInt(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

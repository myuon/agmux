package session

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Idle compaction (experimental "idle_compact", #1007).
//
// While nobody is using agmux, the server's background loop sends /compact to
// Claude sessions whose context has grown large, while their prompt cache is
// still warm. The decision lives in internal/server; this file provides the
// session-side pieces: the per-session facts the decision needs and the send.

// IdleCompactFeature is the experimental flag that enables idle compaction.
const IdleCompactFeature = "idle_compact"

// IdleCompactCommand is the message sent to the Claude CLI. A "/compact" user
// message written to a resident `claude -p --input-format stream-json` process
// runs a manual compaction (compact_boundary with trigger "manual").
const IdleCompactCommand = "/compact"

// IdleCompactLineSubtype is the subtype of the system line agmux records in
// the session stream just before sending IdleCompactCommand, so the UI can
// show that the compaction was started automatically while the user was away.
const IdleCompactLineSubtype = "agmux_idle_compact"

// idleCompactPendingTTL bounds how long a sent compaction is waited for. If its
// turn does not complete within this time the pending entry is ignored.
const idleCompactPendingTTL = 10 * time.Minute

// IdleCompactCandidate holds what the idle-compaction decision needs about a
// session that has a stream process in this Manager.
type IdleCompactCandidate struct {
	ID       string
	Name     string
	Provider ProviderName
	Type     SessionType
	Status   Status
	// OneShot is true for providers that exit after each prompt (Codex/Cursor).
	OneShot bool
	// Alive is false when the holder's CLI process has exited.
	Alive bool
	// RunningTasks is the number of background tasks still running.
	RunningTasks int
	// ContextTokens is the context size of the latest assistant message (or
	// of the latest compaction); 0 if unknown.
	ContextTokens int64
	// LastTurnCompletedAt is when the last turn ended (zero if never).
	LastTurnCompletedAt time.Time
}

// idleCompactPending records compactions sent by SendIdleCompact whose turn
// has not completed yet.
type idleCompactPending struct {
	mu sync.Mutex
	m  map[string]idleCompactPendingEntry
}

type idleCompactPendingEntry struct {
	sentAt time.Time
	// wasRead is true when the session had no unread turn before the
	// compaction; the compaction's own turn then must not make it unread.
	wasRead bool
}

// IdleCompactCandidates returns the sessions that currently have a stream
// process in this Manager. It does not spawn or touch any process.
func (m *Manager) IdleCompactCandidates() ([]IdleCompactCandidate, error) {
	m.streamMu.Lock()
	procs := make(map[string]*HolderStreamProcess, len(m.streamProcesses))
	for id, sp := range m.streamProcesses {
		procs[id] = sp
	}
	m.streamMu.Unlock()

	out := make([]IdleCompactCandidate, 0, len(procs))
	for id, sp := range procs {
		s, err := m.Get(id)
		if err != nil {
			continue
		}
		var completedMs int64
		if err := m.db.QueryRow("SELECT last_turn_completed_at FROM sessions WHERE id = ?", id).Scan(&completedMs); err != nil {
			return nil, fmt.Errorf("read last_turn_completed_at: %w", err)
		}
		c := IdleCompactCandidate{
			ID:            id,
			Name:          s.Name,
			Provider:      s.Provider,
			Type:          s.Type,
			Status:        s.Status,
			OneShot:       sp.IsOneShot(),
			Alive:         !sp.IsExited(),
			RunningTasks:  sp.RunningTasks(),
			ContextTokens: sp.LastContextTokens(),
		}
		if completedMs > 0 {
			c.LastTurnCompletedAt = time.UnixMilli(completedMs)
		}
		out = append(out, c)
	}
	return out, nil
}

// SendIdleCompact sends IdleCompactCommand to the session's live resident
// stream process. It never spawns a holder: a session without a live process
// is skipped with an error. Before sending it records an
// IdleCompactLineSubtype system line in the stream. If the session had no
// unread turn, the compaction's turn is kept from marking it unread.
func (m *Manager) SendIdleCompact(id string, contextTokens int64, idleFor time.Duration) error {
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()
	if !ok || sp.IsExited() {
		return fmt.Errorf("session %s has no live stream process", id)
	}
	if sp.IsOneShot() || sp.ProviderName() != ProviderClaude {
		return fmt.Errorf("session %s is not a resident claude session", id)
	}

	line, err := json.Marshal(map[string]any{
		"type":            "system",
		"subtype":         IdleCompactLineSubtype,
		"context_tokens":  contextTokens,
		"idle_minutes":    int(idleFor.Minutes()),
		"timestamp":       time.Now().UTC().Format(time.RFC3339),
		"agmux_synthetic": true,
	})
	if err != nil {
		return err
	}

	m.idleCompact.mu.Lock()
	if m.idleCompact.m == nil {
		m.idleCompact.m = map[string]idleCompactPendingEntry{}
	}
	m.idleCompact.m[id] = idleCompactPendingEntry{sentAt: time.Now(), wasRead: !m.IsUnread(id)}
	m.idleCompact.mu.Unlock()

	sp.appendLine(string(line))
	if err := sp.SendWithImages(IdleCompactCommand, nil); err != nil {
		m.clearIdleCompactPending(id)
		return err
	}
	return nil
}

// clearIdleCompactPending forgets a pending idle compaction and returns it.
func (m *Manager) clearIdleCompactPending(id string) (idleCompactPendingEntry, bool) {
	m.idleCompact.mu.Lock()
	defer m.idleCompact.mu.Unlock()
	e, ok := m.idleCompact.m[id]
	if ok {
		delete(m.idleCompact.m, id)
	}
	return e, ok
}

// takeIdleCompactKeepRead consumes the pending idle compaction of the session
// (called when one of its turns ends) and reports whether the turn-end must
// keep the session read: the compaction was sent recently to a session that had
// no unread turn.
func (m *Manager) takeIdleCompactKeepRead(id string) bool {
	e, ok := m.clearIdleCompactPending(id)
	return ok && e.wasRead && time.Since(e.sentAt) <= idleCompactPendingTTL
}

// updateStatusKeepRead is UpdateStatus that also moves last_read_at to the
// turn-end time, so the completed turn does not mark the session unread.
func (m *Manager) updateStatusKeepRead(id string, status Status) error {
	now := time.Now()
	_, err := m.db.Exec("UPDATE sessions SET "+turnCompletedSet+", status = ?, updated_at = ?, last_read_at = MAX(last_read_at, ?) WHERE id = ?",
		turnCompletedArgs(status, now, string(status), now, now.UnixMilli(), id)...)
	if err == nil {
		m.fireStatusChange(id, status, "")
	}
	return err
}

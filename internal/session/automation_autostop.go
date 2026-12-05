package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/myuon/agmux/internal/db"
)

// Automation auto-stop (#748).
//
// A session created by an Automation (AutomationID != "") is "armed" at
// creation. When its turn ends it is stopped like Stop does (holder + CLI gone,
// stream file and cliSessionId kept, so it can be resumed), but the status
// becomes archived instead of paused (#857): the run is reachable from the
// loop's run history, so it should not pile up as a paused session. A manual
// Stop still leaves the session paused. Without this every run left an idle
// holder + CLI behind.
//
// The armed state lives in memory (Manager.autoStop, which also holds the
// max-runtime timer) and is mirrored to sessions.auto_stop_armed in the DB
// (#872), so it survives an agmux restart:
//   - any user-originated SendKeys, Reconnect or Restart disarms the session,
//     so a session someone interacts with becomes a normal session;
//   - Stop / Delete disarm it as well.
//
// Turn end: onTurnComplete only fires when no background task/subagent is
// running (holder_stream.go), so a turn that ends with tasks still running
// does not stop the session; the later turn that follows the tasks' completion
// does. A bounded fallback (autoStopMaxRuntime) stops sessions whose tasks
// never finish, but only once they have produced no output for
// autoStopIdleWindow, so a long but healthy run is not killed mid-turn.
// A session that scheduled a wakeup (ScheduleWakeup) which has not fired yet
// is waiting on purpose, so the fallback is postponed until the wakeup time
// plus autoStopWakeupGrace. The postponement stops autoStopHardLimit after the
// session was created, so a session that keeps rescheduling still ends.
//
// Restart: running holders survive an agmux restart, and so does the armed
// flag in the DB. RecoverStreamProcesses re-arms every session recorded as
// armed whose status is working or idle, whatever turn it is in. A working one
// is stopped when its turn ends (including a turn end that happened while
// agmux was down, see claimReplayedTurnEnd). An idle one finished its turn
// while agmux was down or before the stop fired, so it is scheduled for the
// usual turn-end auto-stop right after recovery; tryAutoStop still leaves it
// alone if a background task is running or it went to waiting_input. A session
// the user touched was disarmed in the DB and is never re-armed.

const (
	// defaultAutoStopDelay gives the holder time to flush the final output
	// to the stream file before the process is stopped.
	defaultAutoStopDelay = 3 * time.Second
	// defaultAutoStopMaxRuntime bounds sessions whose background tasks never
	// finish (turn-complete would never fire).
	defaultAutoStopMaxRuntime = 2 * time.Hour
	// defaultAutoStopIdleWindow is how long a session must have been silent
	// before the fallback may stop it; a session with newer output is rechecked
	// after this window instead.
	defaultAutoStopIdleWindow = 30 * time.Minute
	// defaultAutoStopWakeupGrace is how long after a pending wakeup's time
	// the fallback waits before checking again; by then the woken turn has
	// produced output (rechecked by the idle window) or ended (turn-end stop).
	defaultAutoStopWakeupGrace = 5 * time.Minute
	// defaultAutoStopHardLimit bounds how long pending wakeups may postpone
	// the fallback, measured from the session's creation.
	defaultAutoStopHardLimit = 6 * time.Hour
)

func (m *Manager) armAutoStop(id string) {
	maxRuntime := m.autoStopMaxRuntime
	if maxRuntime <= 0 {
		maxRuntime = defaultAutoStopMaxRuntime
	}
	m.autoStopMu.Lock()
	defer m.autoStopMu.Unlock()
	if m.autoStop == nil {
		m.autoStop = make(map[string]*time.Timer)
	}
	if old, ok := m.autoStop[id]; ok && old != nil {
		old.Stop()
	}
	m.autoStop[id] = time.AfterFunc(maxRuntime, func() { m.tryAutoStop(id, true) })
	m.persistAutoStopArmed(id, true)
}

// persistAutoStopArmed mirrors the armed state to sessions.auto_stop_armed.
func (m *Manager) persistAutoStopArmed(id string, armed bool) {
	if m.db == nil {
		return
	}
	v := 0
	if armed {
		v = 1
	}
	if _, err := m.db.Exec("UPDATE sessions SET auto_stop_armed = ? WHERE id = ? AND auto_stop_armed != ?", v, id, v); err != nil {
		m.logger.Warn("failed to persist auto-stop state", "sessionId", id, "armed", armed, "error", err)
	}
}

func (m *Manager) isAutoStopArmed(id string) bool {
	m.autoStopMu.Lock()
	defer m.autoStopMu.Unlock()
	_, ok := m.autoStop[id]
	return ok
}

// disarmAutoStop removes the session from auto-stop. Safe to call for any id.
func (m *Manager) disarmAutoStop(id string) {
	m.autoStopMu.Lock()
	defer m.autoStopMu.Unlock()
	if t, ok := m.autoStop[id]; ok {
		if t != nil {
			t.Stop()
		}
		delete(m.autoStop, id)
	}
	m.persistAutoStopArmed(id, false)
}

// scheduleAutoStop is called when a turn ends. It is a no-op for sessions that
// are not armed (including every non-automation session).
func (m *Manager) scheduleAutoStop(id string) {
	if !m.isAutoStopArmed(id) {
		return
	}
	delay := m.autoStopDelay
	if delay <= 0 {
		delay = defaultAutoStopDelay
	}
	time.AfterFunc(delay, func() { m.tryAutoStop(id, false) })
}

// tryAutoStop stops the session if it is still armed and eligible. It holds
// spawnMu so that it serializes with SendKeys/Restart/model switching. When
// fallback is true (max-runtime timer) running background tasks are ignored and
// a working session may be stopped if it has been silent for the idle window;
// waiting_input is never stopped.
func (m *Manager) tryAutoStop(id string, fallback bool) {
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()

	if !m.isAutoStopArmed(id) {
		return
	}
	s, err := m.Get(id)
	if err != nil {
		m.disarmAutoStop(id)
		return
	}
	switch s.Status {
	case StatusIdle:
	case StatusWorking:
		if !fallback {
			return // a new turn started during the delay
		}
	case StatusWaitingInput:
		return // pending escalation / permission prompt
	default:
		// paused / exited / archived etc.: nothing left to stop.
		m.disarmAutoStop(id)
		return
	}
	if fallback && m.hasRecentOutput(id) {
		m.recheckAutoStopLater(id)
		return
	}
	if fallback {
		if until, ok := m.pendingWakeupDeadline(s); ok {
			m.logger.Info("postponing auto-stop until pending wakeup", "sessionId", id, "until", until)
			m.recheckAutoStopAt(id, until)
			return
		}
	}
	if !fallback {
		m.streamMu.Lock()
		sp := m.streamProcesses[id]
		m.streamMu.Unlock()
		if sp != nil && sp.RunningTasks() > 0 {
			return
		}
	}
	m.logger.Info("auto-stopping automation session", "sessionId", id, "fallback", fallback)
	if err := m.stopAndArchive(id); err != nil {
		m.logger.Warn("auto-stop failed", "sessionId", id, "error", err)
	}
}

// stopAndArchive stops the session like Stop but leaves it archived instead of
// paused. The status goes through UpdateStatusWithHolderPIDClear, the same
// path as the ephemeral archive, so status observers and the session-end hook
// fire as they do for any archive.
func (m *Manager) stopAndArchive(id string) error {
	if _, err := m.Get(id); err != nil {
		return err
	}
	return m.archiveSession(id)
}

// Archive stops the session and leaves it archived. Archiving an already
// archived session is a no-op. An unknown id wraps ErrSessionNotFound.
func (m *Manager) Archive(id string) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	if s.Status == StatusArchived {
		return nil
	}
	return m.archiveSession(id)
}

func (m *Manager) archiveSession(id string) error {
	m.cancelEphemeralTimeout(id)
	m.disarmAutoStop(id)
	m.stopStreamProcess(id)
	return m.UpdateStatusWithHolderPIDClear(id, StatusArchived)
}

func (m *Manager) autoStopIdle() time.Duration {
	if m.autoStopIdleWindow > 0 {
		return m.autoStopIdleWindow
	}
	return defaultAutoStopIdleWindow
}

// hasRecentOutput reports whether the session's stream file was written within
// the idle window. An unreadable stream counts as no recent output.
func (m *Manager) hasRecentOutput(id string) bool {
	dir, err := db.StreamsDir()
	if err != nil {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, id+".jsonl"))
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) < m.autoStopIdle()
}

// recheckAutoStopLater re-runs the fallback after the idle window, if the
// session is still armed.
func (m *Manager) recheckAutoStopLater(id string) {
	m.autoStopMu.Lock()
	defer m.autoStopMu.Unlock()
	if _, ok := m.autoStop[id]; !ok {
		return
	}
	m.autoStop[id] = time.AfterFunc(m.autoStopIdle(), func() { m.tryAutoStop(id, true) })
}

// recheckAutoStopAt re-runs the fallback at the given time, if the session is
// still armed.
func (m *Manager) recheckAutoStopAt(id string, at time.Time) {
	m.autoStopMu.Lock()
	defer m.autoStopMu.Unlock()
	if _, ok := m.autoStop[id]; !ok {
		return
	}
	m.autoStop[id] = time.AfterFunc(time.Until(at), func() { m.tryAutoStop(id, true) })
}

// pendingWakeupDeadline returns when the fallback should look again if the
// session has a scheduled wakeup that has not fired yet: the wakeup time plus
// the grace period, capped at the hard limit from creation. ok is false when
// there is no pending wakeup or the hard limit has passed.
func (m *Manager) pendingWakeupDeadline(s *Session) (time.Time, bool) {
	wake, ok := lastScheduledWakeup(s.ID)
	now := time.Now()
	if !ok || !wake.After(now) {
		return time.Time{}, false
	}
	grace := m.autoStopWakeupGrace
	if grace <= 0 {
		grace = defaultAutoStopWakeupGrace
	}
	hard := m.autoStopHardLimit
	if hard <= 0 {
		hard = defaultAutoStopHardLimit
	}
	until := wake.Add(grace)
	if limit := s.CreatedAt.Add(hard); until.After(limit) {
		until = limit
	}
	if !until.After(now) {
		return time.Time{}, false
	}
	return until, true
}

// lastScheduledWakeup returns the time of the latest ScheduleWakeup recorded
// in the session's stream file. Claude Code reports it in the tool result as
// tool_use_result.scheduledFor (epoch milliseconds); a later call replaces an
// earlier one, so only the last one counts.
func lastScheduledWakeup(id string) (time.Time, bool) {
	dir, err := db.StreamsDir()
	if err != nil {
		return time.Time{}, false
	}
	f, err := os.Open(filepath.Join(dir, id+".jsonl"))
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	var last int64
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if bytes.Contains(line, []byte(`"scheduledFor"`)) {
			var ev struct {
				ToolUseResult struct {
					ScheduledFor int64 `json:"scheduledFor"`
				} `json:"tool_use_result"`
			}
			if json.Unmarshal(line, &ev) == nil && ev.ToolUseResult.ScheduledFor > 0 {
				last = ev.ToolUseResult.ScheduledFor
			}
		}
		if err != nil {
			if err != io.EOF {
				return time.Time{}, false
			}
			break
		}
	}
	if last == 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(last), true
}

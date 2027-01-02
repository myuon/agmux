package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	gonanoid "github.com/matoous/go-nanoid/v2"
	"github.com/myuon/agmux/internal/claudeauth"
	"github.com/myuon/agmux/internal/db"
)

type Manager struct {
	db                 *sql.DB
	claudeCommand      string
	codexCommand       string
	cursorCommand      string
	permissionMode     string
	apiPort            int
	systemPrompt       string
	claudeDefaultModel string
	codexDefaultModel  string
	cursorDefaultModel string
	notifyInterval     time.Duration
	streamProcesses    map[string]*HolderStreamProcess
	streamMu           sync.Mutex
	// idleCompact tracks compactions sent by SendIdleCompact (#1007).
	idleCompact idleCompactPending
	// deletingSet tracks sessions currently being deleted so that auto-recovery
	// (RecoverStreamProcesses, SendKeysWithImages) does not spawn a new holder
	// while Delete() is in progress.
	deletingSet map[string]struct{}
	deletingMu  sync.Mutex
	// spawnMu prevents concurrent holder spawns for the same session in SendKeysWithImages.
	spawnMu sync.Mutex
	// ephemeralCancels stores cancel functions for active ephemeral timeout goroutines.
	// When a session is manually stopped/deleted/archived, its cancel func is invoked
	// so the goroutine exits immediately rather than leaking until the timer fires.
	ephemeralCancels   map[string]context.CancelFunc
	ephemeralCancelsMu sync.Mutex
	logger             *slog.Logger
	onNewLines         func(sessionID string, newLines []string, total int)
	onStatusChange     func(sessionID string, status Status, lastError string)
	onSessionEnd       func(sessionID string)
	onContextUsage     func(sessionID string, contextTokens, contextWindow int64)
	onNameChange       func(sessionID, name string)
	// onClaudeLoginRequired fires when a claude session's CLI reports that
	// its login is gone (see internal/claudeauth). nil = not wired.
	onClaudeLoginRequired func(sessionID, reason string)
	// titleGenerator overrides the auto-title generator (nil = claude -p haiku).
	titleGenerator  TitleGenerator
	backgroundTasks *BackgroundTaskStore
	// autoStop tracks automation-created sessions that are still "armed" for
	// auto-stop (see automation_autostop.go). Presence in the map means armed;
	// the value is the max-runtime fallback timer. In-memory only.
	autoStopMu          sync.Mutex
	autoStop            map[string]*time.Timer
	autoStopDelay       time.Duration // 0 = defaultAutoStopDelay
	autoStopMaxRuntime  time.Duration // 0 = defaultAutoStopMaxRuntime
	autoStopIdleWindow  time.Duration // silence required before the fallback stops a session
	autoStopWakeupGrace time.Duration // 0 = defaultAutoStopWakeupGrace
	autoStopHardLimit   time.Duration // 0 = defaultAutoStopHardLimit
	// startHolderFn overrides StartHolderStreamProcess in tests (nil = real spawn).
	startHolderFn func(opts StreamOpts, provider Provider) (*HolderStreamProcess, error)
}

const nanoidAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"

func newSessionID() (string, error) {
	return gonanoid.Generate(nanoidAlphabet, 5)
}

func NewManager(db *sql.DB, claudeCommand string, permissionMode string, apiPort int, logger *slog.Logger, systemPrompt string) *Manager {
	if claudeCommand == "" {
		claudeCommand = "claude"
	}
	if logger == nil {
		logger = slog.Default()
	}
	if systemPrompt == "" {
		systemPrompt = defaultSystemPrompt
	}
	m := &Manager{
		db:               db,
		claudeCommand:    claudeCommand,
		codexCommand:     "codex",
		cursorCommand:    "agent",
		permissionMode:   permissionMode,
		apiPort:          apiPort,
		systemPrompt:     systemPrompt,
		streamProcesses:  make(map[string]*HolderStreamProcess),
		deletingSet:      make(map[string]struct{}),
		ephemeralCancels: make(map[string]context.CancelFunc),
		logger:           logger.With("component", "session_manager"),
		backgroundTasks:  NewBackgroundTaskStore(db),
	}
	addHolderExitObserver(m.clearReapedHolderPID)
	return m
}

// clearReapedHolderPID clears sessions.holder_pid once that holder has been
// reaped. After the reap the OS may reuse the PID for an unrelated process,
// so a holder_pid left behind (e.g. after a normal exit 0, which keeps the
// session idle/running) could later make killStaleHolder or Delete signal
// that process. The update is conditional on the PID so that a newer
// holder's PID is never cleared. Status is not touched.
func (m *Manager) clearReapedHolderPID(sessionID string, pid int) {
	res, err := m.db.Exec("UPDATE sessions SET holder_pid = 0 WHERE id = ? AND holder_pid = ?", sessionID, pid)
	if err != nil {
		m.logger.Debug("clear reaped holder_pid failed", "sessionId", sessionID, "pid", pid, "error", err)
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		m.logger.Info("cleared holder_pid of reaped holder", "sessionId", sessionID, "holderPid", pid)
	}
}

// BackgroundTasks returns the manager's background task store.
func (m *Manager) BackgroundTasks() *BackgroundTaskStore {
	return m.backgroundTasks
}

// AnnotateSubagentOwnedTaskLines marks system task_* lines that belong to
// subagent-owned tasks with `"owned_by_subagent":true` so the frontend can
// hide them from the main timeline. Performs at most one DB query, and only
// when some line looks task-related.
func (m *Manager) AnnotateSubagentOwnedTaskLines(sessionID string, lines []string) []string {
	if m.backgroundTasks == nil {
		return lines
	}
	hasTask := false
	for _, l := range lines {
		if strings.Contains(l, `"task_id"`) {
			hasTask = true
			break
		}
	}
	if !hasTask {
		return lines
	}
	owned, err := m.backgroundTasks.SubagentOwnedTaskIDs(sessionID)
	if err != nil {
		m.logger.Warn("lookup subagent-owned tasks failed", "sessionId", sessionID, "error", err)
		return lines
	}
	return AnnotateSubagentOwnedTaskLines(lines, owned)
}

// ListBackgroundTasks returns the persisted background tasks for the session.
func (m *Manager) ListBackgroundTasks(sessionID string) ([]BackgroundTask, error) {
	if m.backgroundTasks == nil {
		return []BackgroundTask{}, nil
	}
	return m.backgroundTasks.List(sessionID)
}

// ManagedHolderPIDs returns the PIDs of all holder processes currently managed by this Manager.
// DB holder_pid is always positive for active sessions, so querying the DB is sufficient.
func (m *Manager) ManagedHolderPIDs() []int {
	rows, err := m.db.Query("SELECT holder_pid FROM sessions WHERE holder_pid > 0")
	if err != nil {
		return nil
	}
	defer rows.Close()

	var pids []int
	for rows.Next() {
		var pid int
		if err := rows.Scan(&pid); err == nil {
			pids = append(pids, pid)
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return pids
}

// SetCodexCommand sets the codex command for the manager.
func (m *Manager) SetCodexCommand(cmd string) {
	if cmd != "" {
		m.codexCommand = cmd
	}
}

// SetCursorCommand sets the cursor agent command for the manager.
func (m *Manager) SetCursorCommand(cmd string) {
	if cmd != "" {
		m.cursorCommand = cmd
	}
}

// SetDefaultModels configures provider-specific default models.
func (m *Manager) SetDefaultModels(claudeDefaultModel, codexDefaultModel string) {
	m.claudeDefaultModel = claudeDefaultModel
	m.codexDefaultModel = codexDefaultModel
}

// SetCursorDefaultModel configures the default model used for Cursor sessions
// when no explicit --model is provided.
func (m *Manager) SetCursorDefaultModel(model string) {
	m.cursorDefaultModel = model
}

// SetOnNewLines sets a callback that fires when new stream lines arrive for any session.
func (m *Manager) SetOnNewLines(fn func(sessionID string, newLines []string, total int)) {
	m.onNewLines = fn
}

// SetOnStatusChange sets a callback that fires when a session status changes.
func (m *Manager) SetOnStatusChange(fn func(sessionID string, status Status, lastError string)) {
	m.onStatusChange = fn
}

// SetOnSessionEnd sets a callback that fires when a session ends: it is
// stopped, deleted, or its status becomes paused/exited/archived. It may fire
// more than once for the same session, so the callback must be idempotent.
func (m *Manager) SetOnSessionEnd(fn func(sessionID string)) {
	m.onSessionEnd = fn
}

func (m *Manager) fireSessionEnd(id string) {
	if m.onSessionEnd != nil {
		m.onSessionEnd(id)
	}
}

// fireStatusChange notifies status observers after a successful status update.
func (m *Manager) fireStatusChange(id string, status Status, lastError string) {
	if m.onStatusChange != nil {
		m.onStatusChange(id, status, lastError)
	}
	switch status {
	case StatusPaused, StatusExited, StatusArchived:
		m.fireSessionEnd(id)
	}
}

// SetOnContextUsage sets a callback that fires when a session's context token usage changes.
func (m *Manager) SetOnContextUsage(fn func(sessionID string, contextTokens, contextWindow int64)) {
	m.onContextUsage = fn
}

// getProvider returns a Provider for the given provider name.
func (m *Manager) getProvider(name ProviderName) Provider {
	switch name {
	case ProviderCodex:
		return GetProvider(ProviderCodex, m.codexCommand, "")
	case ProviderCursor:
		return GetProvider(ProviderCursor, m.cursorCommand, "")
	default:
		return GetProvider(ProviderClaude, m.claudeCommand, m.permissionMode)
	}
}

// SystemPrompt returns the system prompt used for sessions.
func (m *Manager) SystemPrompt() string {
	return m.systemPrompt
}

// buildEffectiveSystemPrompt returns the effective system prompt by combining
// the global default system prompt with a per-session custom system prompt.
func (m *Manager) buildEffectiveSystemPrompt(customSystemPrompt string) string {
	if customSystemPrompt == "" {
		return m.systemPrompt
	}
	return m.systemPrompt + "\n\n" + customSystemPrompt
}

// buildOneShotResumeOpts constructs the StreamOpts used when SendKeysWithImages
// auto-recovers a one-shot provider session (Codex/Cursor) that has already
// completed at least one turn. The resulting opts must always carry
// Resume = true and a non-empty CLISessionID — these invariants are what the
// regression test for issue #646 asserts. Extracted as a pure function so the
// test does not have to reproduce SendKeysWithImages' branch-selection logic
// and the actual StreamOpts shape is checked directly.
func buildOneShotResumeOpts(s *Session, text, mcpPath, effectiveSP, cliSessionID string, apiPort int) StreamOpts {
	return StreamOpts{
		SessionID:     s.ID,
		ProjectPath:   s.ProjectPath,
		MCPConfigPath: mcpPath,
		SystemPrompt:  effectiveSP,
		InitialPrompt: text,
		Resume:        true,
		CLISessionID:  cliSessionID,
		Model:         s.Model,
		APIPort:       apiPort,
		ClearOffset:   s.ClearOffset,
	}
}

// buildOneShotFirstSendOpts constructs the StreamOpts used when
// SendKeysWithImages takes the lazy-first-send branch for a one-shot provider
// session that was created without an initial prompt. Resume is always false
// here and CLISessionID is left empty so the CLI starts a fresh conversation.
// See issue #643.
func buildOneShotFirstSendOpts(s *Session, text, mcpPath, effectiveSP string, apiPort int) StreamOpts {
	return StreamOpts{
		SessionID:     s.ID,
		ProjectPath:   s.ProjectPath,
		MCPConfigPath: mcpPath,
		SystemPrompt:  effectiveSP,
		InitialPrompt: text,
		Resume:        false,
		Model:         s.Model,
		APIPort:       apiPort,
		ClearOffset:   s.ClearOffset,
	}
}

// RecoverStreamProcesses recovers stream processes for all sessions with holder_pid > 0.
// If a holder process is still alive (survived server restart), reconnect to it.
// Otherwise, start a new holder process with --resume.
func (m *Manager) RecoverStreamProcesses() {
	// An auto-title generation interrupted by a restart (or started by a
	// short-lived CLI process) never completes: make it eligible again.
	if _, err := m.db.Exec("UPDATE sessions SET name_source = ? WHERE name_source = ?", NameSourceDefault, NameSourceGenerating); err != nil {
		m.logger.Error("recover stream processes: reset auto-title state failed", "error", err)
	}
	rows, err := m.db.Query(
		`SELECT id, project_path, provider, cli_session_id, model, system_prompt, holder_pid, clear_offset, conversation_started, auto_stop_armed, status FROM sessions WHERE holder_pid > 0`,
	)
	if err != nil {
		m.logger.Error("recover stream processes: query failed", "error", err)
		return
	}
	defer rows.Close()

	// Turn ends found in stream files are applied after the rows are closed:
	// the turn-end callback writes to the DB.
	var replayed []replayedTurnEnd
	// Automation runs still armed for auto-stop (#872). Armed after the rows
	// are closed: armAutoStop writes to the DB.
	var rearm []string
	var rearmIdle []string
	// One-shot sessions whose holder is gone. Cleared after the rows are
	// closed: the update writes to the DB.
	var deadOneShot []deadOneShotHolder

	for rows.Next() {
		var id, projectPath, providerStr, dbCliSessionID, dbModel string
		var dbSystemPrompt sql.NullString
		var holderPID int
		var clearOffset int64
		var conversationStartedInt, autoStopArmedInt int
		var recStatus string
		if err := rows.Scan(&id, &projectPath, &providerStr, &dbCliSessionID, &dbModel, &dbSystemPrompt, &holderPID, &clearOffset, &conversationStartedInt, &autoStopArmedInt, &recStatus); err != nil {
			m.logger.Error("recover stream processes: scan failed", "error", err)
			continue
		}
		conversationStarted := conversationStartedInt != 0

		// Skip sessions currently being deleted to avoid spawning a new holder
		// in the window between Delete() killing the old holder and removing the DB record.
		m.deletingMu.Lock()
		_, isDeleting := m.deletingSet[id]
		m.deletingMu.Unlock()
		if isDeleting {
			m.logger.Info("recover: skipping session currently being deleted", "sessionId", id)
			continue
		}

		// Re-arm automation auto-stop for a session recorded as armed (see
		// automation_autostop.go: restart behavior).
		if autoStopArmedInt != 0 {
			switch Status(recStatus) {
			case StatusWorking:
				rearm = append(rearm, id)
			case StatusIdle:
				rearm = append(rearm, id)
				rearmIdle = append(rearmIdle, id)
			}
		}

		provider := m.getProvider(ProviderName(providerStr))
		mcpPath, err := provider.SetupMCP(id, m.apiPort)
		if err != nil {
			m.logger.Error("recover stream processes: mcp config failed", "sessionId", id, "error", err)
			continue
		}
		// Prefer DB-stored cli_session_id; fall back to JSONL file scan
		cliSessionID := dbCliSessionID
		if cliSessionID == "" {
			cliSessionID = ReadCLISessionID(id, provider, clearOffset)
		}
		// Backfill model from JSONL if not stored in DB
		if dbModel == "" {
			if model := ReadModelFromStream(id, provider); model != "" {
				dbModel = model
				_ = m.UpdateModel(id, model)
			}
		}
		customPrompt := ""
		if dbSystemPrompt.Valid {
			customPrompt = dbSystemPrompt.String
		}

		opts := StreamOpts{
			SessionID:     id,
			ProjectPath:   projectPath,
			MCPConfigPath: mcpPath,
			SystemPrompt:  m.buildEffectiveSystemPrompt(customPrompt),
			Resume:        conversationStarted,
			CLISessionID:  cliSessionID,
			Model:         dbModel,
			APIPort:       m.apiPort,
			ClearOffset:   clearOffset,
		}

		// Rebuild background_tasks DB from the JSONL so the API reflects
		// the current task list before any new live lines arrive.
		if m.backgroundTasks != nil {
			if err := m.backgroundTasks.RebuildFromJSONL(id, clearOffset); err != nil {
				m.logger.Warn("failed to rebuild background tasks from JSONL", "sessionId", id, "error", err)
			}
		}

		// Try to reconnect to existing holder first
		if holderPID > 0 && IsHolderAlive(holderPID) {
			m.logger.Info("holder still alive, reconnecting", "sessionId", id, "holderPid", holderPID)
			sp, err := ReconnectHolderStreamProcess(opts, provider, holderPID)
			if err != nil {
				m.logger.Warn("reconnect to holder failed, will start new holder", "sessionId", id, "error", err)
				m.killStaleHolder(id)
			} else {
				m.wireSessionIDCallback(id, sp)
				replayed = m.claimReplayedTurnEnd(id, sp, Status(recStatus), replayed)
				sp.recoveredAt = time.Now()
				// Register before reading: the holder may report its exit
				// right away, and the exit callback removes the map entry.
				m.streamMu.Lock()
				m.streamProcesses[id] = sp
				m.streamMu.Unlock()
				sp.StartReadLoop()
				m.logger.Info("reconnected to existing holder", "sessionId", id, "holderPid", holderPID)
				continue
			}
		}

		// One-shot providers (Codex/Cursor) take the prompt as a positional
		// arg and exit after each turn, so their holder_pid stays set after a
		// normal exit. Spawning a holder here has no prompt to give and the
		// CLI fails with exit code 1 ("No prompt provided via stdin"). Clear
		// holder_pid instead: the next send spawns the CLI with the prompt.
		if provider.IsOneShot() {
			deadOneShot = append(deadOneShot, deadOneShotHolder{id: id, status: Status(recStatus)})
			if autoStopArmedInt != 0 && Status(recStatus) == StatusWorking {
				rearmIdle = append(rearmIdle, id)
			}
			continue
		}

		// Start new holder process
		sp, err := StartHolderStreamProcess(opts, provider)
		if err != nil {
			m.logger.Error("recover stream processes: start holder failed", "sessionId", id, "error", err)
			continue
		}
		m.wireSessionIDCallback(id, sp)
		replayed = m.claimReplayedTurnEnd(id, sp, Status(recStatus), replayed)
		sp.StartReadLoop()
		m.streamMu.Lock()
		m.streamProcesses[id] = sp
		m.streamMu.Unlock()
		m.recordRespawnedHolder(id, sp.HolderPID())
		m.logger.Info("recovered stream process via new holder", "sessionId", id, "holderPid", sp.HolderPID())
	}
	if err := rows.Err(); err != nil {
		m.logger.Error("recover stream processes: rows iteration error", "error", err)
	}
	rows.Close()
	for _, d := range deadOneShot {
		m.recoverDeadOneShotHolder(d.id, d.status)
	}
	// Arm before applying replayed turn ends, so a turn that ended while agmux
	// was down stops the run like a live turn end does.
	for _, id := range rearm {
		m.armAutoStop(id)
	}
	for _, r := range replayed {
		m.applyReplayedTurnEnd(r)
	}
	// An armed run that is already idle finished its turn before the stop
	// fired: stop it now, through the same checks as a turn end.
	for _, id := range rearmIdle {
		m.scheduleAutoStop(id)
	}

	// Recover ephemeral timeout goroutines for active ephemeral sessions
	m.recoverEphemeralTimeouts()
}

// recoveryExitWindow is how long after reconnecting at recovery a termination
// of the holder is attributed to a SIGTERM it received before the reconnect.
// The CLI takes a few seconds to exit after the holder gets the signal.
const recoveryExitWindow = 10 * time.Second

// exitCodeSIGTERM is the exit code of a CLI terminated by SIGTERM (128 + 15).
const exitCodeSIGTERM = 143

// wasTerminatingAtRecovery reports whether exitErr means that the holder was
// already being terminated when RecoverStreamProcesses reconnected to it. Such
// a holder still passes the liveness check and the handshake, then exits.
// Other exit codes are real CLI failures. One-shot providers are excluded:
// they cannot be respawned without a prompt.
func (sp *HolderStreamProcess) wasTerminatingAtRecovery(exitErr error) bool {
	if sp.recoveredAt.IsZero() || time.Since(sp.recoveredAt) > recoveryExitWindow || sp.IsOneShot() {
		return false
	}
	var cliErr *cliExitError
	if errors.As(exitErr, &cliErr) {
		return cliErr.code == exitCodeSIGTERM
	}
	// Connected after the holder broadcast its exit event.
	return errors.Is(exitErr, errHolderConnEOF)
}

// respawnTerminatedHolder replaces the holder oldPID, which exited right after
// recovery reconnected to it (see wasTerminatingAtRecovery). The session
// status is kept. If no new holder can be started the session becomes exited
// with the original exit error.
func (m *Manager) respawnTerminatedHolder(id string, oldPID int, exitErr error) {
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()

	m.deletingMu.Lock()
	_, isDeleting := m.deletingSet[id]
	m.deletingMu.Unlock()
	if isDeleting {
		return
	}
	s, err := m.Get(id)
	if err != nil {
		m.logger.Error("recover: failed to load session to respawn its holder", "sessionId", id, "error", err)
		return
	}
	m.streamMu.Lock()
	_, replaced := m.streamProcesses[id]
	m.streamMu.Unlock()
	// Someone else replaced or stopped the session while we waited for spawnMu.
	if replaced || s.HolderPID != oldPID || s.Status == StatusPaused || s.Status == StatusExited || s.Status == StatusArchived {
		return
	}

	cliSessionID := s.CliSessionID
	if cliSessionID == "" {
		cliSessionID = ReadCLISessionID(id, m.getProvider(s.Provider), s.ClearOffset)
	}
	if err := m.respawnHolderLocked(s, s.ConversationStarted, cliSessionID, nil); err != nil {
		m.logger.Error("recover: failed to respawn terminated holder", "sessionId", id, "error", err)
		if err := m.UpdateStatusWithError(id, StatusExited, exitErr.Error()); err != nil {
			m.logger.Error("failed to update status after process exit", "sessionId", id, "error", err)
		}
		return
	}
	m.logger.Info("recovered stream process via new holder", "sessionId", id, "oldHolderPid", oldPID)
}

// deadOneShotHolder is a one-shot session found at recovery whose holder is
// not alive.
type deadOneShotHolder struct {
	id     string
	status Status
}

// recoverDeadOneShotHolder handles, at recovery, a one-shot session (Codex/
// Cursor) whose holder is gone. Nothing is spawned: the CLI needs the next
// prompt as a positional arg, which SendKeys provides. holder_pid is cleared
// so the session is not picked up again by the next recovery. A session still
// recorded as working has no CLI left to finish the turn, so it becomes idle.
func (m *Manager) recoverDeadOneShotHolder(id string, status Status) {
	m.logger.Info("recover: one-shot holder is not alive, clearing holder_pid without spawning", "sessionId", id)
	if status == StatusWorking {
		if err := m.UpdateStatusWithHolderPIDClear(id, StatusIdle); err != nil {
			m.logger.Error("recover: failed to set one-shot session idle", "sessionId", id, "error", err)
		}
		return
	}
	m.updateHolderPID(id, 0)
}

// replayedTurnEnd is a turn end found in a stream file at recovery that is
// still to be applied (see claimReplayedTurnEnd).
type replayedTurnEnd struct {
	id  string
	sp  *HolderStreamProcess
	end TurnEnd
}

// claimReplayedTurnEnd handles a turn that ended while no daemon was
// connected to the holder (#855). The holder keeps the CLI running and keeps
// writing the stream file across a daemon restart, but it does not buffer
// lines for a client that is not connected, so a result event emitted during
// the restart reaches only the file and the session would stay working
// forever. When the stream file loaded at recovery ends with a finished turn
// and the session is still recorded as working, the turn end is appended to
// pending, to be applied by applyReplayedTurnEnd.
//
// Must be called after wireSessionIDCallback and before StartReadLoop: it
// tells sp to ignore the same event if it is also read from the socket, so
// the turn end is never handled twice.
func (m *Manager) claimReplayedTurnEnd(id string, sp *HolderStreamProcess, status Status, pending []replayedTurnEnd) []replayedTurnEnd {
	if status != StatusWorking {
		return pending
	}
	end := sp.ReplayedTurnEnd()
	if end == TurnEndNone {
		return pending
	}
	sp.MarkReplayedTurnEndHandled()
	return append(pending, replayedTurnEnd{id: id, sp: sp, end: end})
}

// applyReplayedTurnEnd runs the turn-end callbacks wired by
// wireSessionIDCallback as if the event had arrived live: idle status,
// conversation_started, automation auto-stop, pending model switch.
func (m *Manager) applyReplayedTurnEnd(r replayedTurnEnd) {
	r.sp.mu.RLock()
	onComplete, onFailed := r.sp.onTurnComplete, r.sp.onTurnFailed
	r.sp.mu.RUnlock()
	m.logger.Info("recover: stream file ends with a finished turn while status is working, applying turn end",
		"sessionId", r.id, "turnEnd", r.end)
	switch r.end {
	case TurnEndComplete:
		if onComplete != nil {
			onComplete(r.id)
		}
	case TurnEndFailed:
		if onFailed != nil {
			onFailed(r.id)
		}
	}
}

// ephemeralTimeoutEntry holds the data scanned from a single row in recoverEphemeralTimeouts.
type ephemeralTimeoutEntry struct {
	id             string
	parentID       string
	timeoutSeconds int
	createdAt      time.Time
}

// recoverEphemeralTimeouts scans ephemeral sessions with a timeout that are still
// in an active state (working/idle) and restarts their timeout goroutines with
// the remaining time based on created_at + timeout - now.
func (m *Manager) recoverEphemeralTimeouts() {
	rows, err := m.db.Query(
		`SELECT id, parent_session_id, ephemeral_timeout_seconds, created_at
		 FROM sessions
		 WHERE type = ? AND ephemeral_timeout_seconds IS NOT NULL AND status IN (?, ?)`,
		string(TypeEphemeral), string(StatusWorking), string(StatusIdle),
	)
	if err != nil {
		m.logger.Error("recover ephemeral timeouts: query failed", "error", err)
		return
	}

	// Collect all rows before closing so subsequent DB writes don't compete for the connection.
	var entries []ephemeralTimeoutEntry
	for rows.Next() {
		var id string
		var parentSessionID sql.NullString
		var timeoutSeconds int
		var createdAt time.Time
		if err := rows.Scan(&id, &parentSessionID, &timeoutSeconds, &createdAt); err != nil {
			m.logger.Error("recover ephemeral timeouts: scan failed", "error", err)
			continue
		}
		parentID := ""
		if parentSessionID.Valid {
			parentID = parentSessionID.String
		}
		entries = append(entries, ephemeralTimeoutEntry{
			id:             id,
			parentID:       parentID,
			timeoutSeconds: timeoutSeconds,
			createdAt:      createdAt,
		})
	}
	if err := rows.Err(); err != nil {
		m.logger.Error("recover ephemeral timeouts: rows iteration error", "error", err)
	}
	rows.Close()

	now := time.Now()
	for _, e := range entries {
		deadline := e.createdAt.Add(time.Duration(e.timeoutSeconds) * time.Second)
		remaining := deadline.Sub(now)

		if remaining <= 0 {
			// Already expired, archive immediately
			m.logger.Info("ephemeral session already expired, archiving now",
				"sessionId", e.id, "deadline", deadline)
			m.stopStreamProcess(e.id)
			// Atomically update status and clear holder_pid in one query
			if err := m.UpdateStatusWithHolderPIDClear(e.id, StatusArchived); err != nil {
				m.logger.Error("recover ephemeral timeouts: failed to archive",
					"sessionId", e.id, "error", err)
			}
			if e.parentID != "" {
				timeout := time.Duration(e.timeoutSeconds) * time.Second
				msg := fmt.Sprintf("[system] Ephemeral session %s has been archived due to timeout (%s).", e.id, timeout)
				if err := m.SendKeys(e.parentID, msg); err != nil {
					m.logger.Warn("recover ephemeral timeouts: failed to notify parent",
						"sessionId", e.id, "parentSessionId", e.parentID, "error", err)
				}
			}
		} else {
			m.logger.Info("restarting ephemeral timeout goroutine",
				"sessionId", e.id, "remaining", remaining)
			m.startEphemeralTimeout(e.id, e.parentID, remaining)
		}
	}
	if err := rows.Err(); err != nil {
		m.logger.Error("recover ephemeral timeouts: rows iteration error", "error", err)
	}
}

// updateHolderPID persists the holder PID to the database.
func (m *Manager) updateHolderPID(id string, pid int) {
	if _, err := m.db.Exec("UPDATE sessions SET holder_pid = ?, updated_at = ? WHERE id = ?", pid, time.Now(), id); err != nil {
		m.logger.Error("failed to update holder_pid", "sessionId", id, "pid", pid, "error", err)
	}
}

// recordRespawnedHolder records the PID of a holder newly spawned by the
// send-time auto-recovery or by RecoverStreamProcesses at daemon startup, and
// clears last_error. The error belonged to the
// previous holder; once a fresh one is running it is stale, the same as after
// Reconnect / Restart.
func (m *Manager) recordRespawnedHolder(id string, pid int) {
	if _, err := m.db.Exec("UPDATE sessions SET holder_pid = ?, last_error = NULL, updated_at = ? WHERE id = ?", pid, time.Now(), id); err != nil {
		m.logger.Error("failed to record respawned holder", "sessionId", id, "pid", pid, "error", err)
	}
}

// adoptLiveHolder connects to the session's holder recorded in the DB if that
// process is still alive, registers it as the session's stream process and
// returns it. It returns nil when there is no live holder or the connection
// fails; callers then fall back to (re)spawning a holder.
//
// Must be called with spawnMu held.
func (m *Manager) adoptLiveHolder(s *Session, provider Provider, opts StreamOpts) *HolderStreamProcess {
	var holderPID int
	if err := m.db.QueryRow("SELECT holder_pid FROM sessions WHERE id = ?", s.ID).Scan(&holderPID); err != nil {
		return nil
	}
	if holderPID <= 0 || !IsHolderAlive(holderPID) {
		return nil
	}
	sp, err := ReconnectHolderStreamProcess(opts, provider, holderPID)
	if err != nil {
		m.logger.Warn("send: live holder found but reconnect failed, will replace it", "sessionId", s.ID, "holderPid", holderPID, "error", err)
		return nil
	}
	m.wireSessionIDCallback(s.ID, sp)
	sp.StartReadLoop()
	m.streamMu.Lock()
	m.streamProcesses[s.ID] = sp
	m.streamMu.Unlock()
	m.logger.Info("send: attached to live holder instead of replacing it", "sessionId", s.ID, "holderPid", holderPID)
	return sp
}

// killStaleHolder checks the DB for the session's current holder_pid and, if the process
// is still alive, sends SIGTERM and waits for graceful shutdown. Falls back to SIGKILL if
// SIGTERM does not terminate the process within the timeout. This prevents the race where
// SIGKILL leaves claude CLI holding the session lock file, causing "Session ID is already
// in use" when the new holder spawns immediately after.
func (m *Manager) killStaleHolder(sessionID string) {
	var holderPID int
	if err := m.db.QueryRow("SELECT holder_pid FROM sessions WHERE id = ?", sessionID).Scan(&holderPID); err != nil {
		// Session may not exist yet or query failed; nothing to kill
		return
	}
	if holderPID <= 0 {
		return
	}
	if !IsHolderAlive(holderPID) {
		return
	}
	// Send SIGTERM only to the holder process (not the process group).
	// The holder's SIGTERM handler closes stdin, which triggers claude CLI's
	// graceful shutdown and session lock release. Sending SIGTERM to the entire
	// group would kill claude CLI directly (exit 143), leaving the lock file.
	syscall.Kill(holderPID, syscall.SIGTERM)
	waitForProcessExit(holderPID, 5*time.Second, 100*time.Millisecond)
	if !IsHolderAlive(holderPID) {
		m.logger.Info("killStaleHolder: terminated stale holder via SIGTERM", "sessionId", sessionID, "holderPid", holderPID)
		return
	}
	// Fallback: SIGTERM did not work; kill the entire process group
	syscall.Kill(-holderPID, syscall.SIGKILL)
	waitForProcessExit(holderPID, 3*time.Second, 100*time.Millisecond)
	m.logger.Info("killStaleHolder: killed stale holder via SIGKILL (SIGTERM fallback)", "sessionId", sessionID, "holderPid", holderPID)
}

// CreateOpts contains optional parameters for creating a session.
type CreateOpts struct {
	Provider                ProviderName
	Model                   string
	FullAuto                bool   // enable full-auto mode (bypasses permission prompts for Codex)
	SystemPrompt            string // per-session custom system prompt (appended to defaultSystemPrompt)
	ParentSessionID         string // parent session ID for sub-session creation
	RoleTemplate            string // name of the role template used to create this session
	Ephemeral               bool   // create as ephemeral session
	EphemeralTimeoutSeconds *int   // timeout in seconds for ephemeral sessions
	AutomationID            string // ID of the automation that created this session (empty for manual sessions)
	AutoName                bool   // name is a UI default; auto-title it from the first user message (#770)
	CreatedBySessionID      string // session that created this one (AGMUX_SESSION_ID); recorded for project membership (#805)
	// AutoStop arms the same turn-end stop-and-archive that Automation runs
	// get, for one-shot sessions started by agmux itself (e.g. learning inbox
	// apply sessions) that would otherwise stay idle forever.
	AutoStop bool
}

// initialCreateStatus returns the status a freshly created session must be
// INSERTed with. It is shared by Create and Fork.
//
// When a holder was spawned AND an initial prompt was handed to the CLI, that
// first turn is already running, so the session must start as "working" — the
// same transition the send endpoint performs after SendKeysWithImages. The
// turn-complete callback wired in Create (SetOnTurnComplete) sets it back to
// idle once the CLI emits its result event. Without this, a session started
// via POST /api/sessions with a prompt stayed "idle" for the whole first turn
// and UI that keys off "working" (e.g. the running-tool spinner) never
// engaged. See issue #708.
//
// Sessions created without a prompt — and one-shot providers whose holder
// spawn is deferred to the first send (holderSpawned = false, see #643) — have
// nothing running yet and start idle. Fork always satisfies both conditions
// (it rejects an empty initialPrompt and fails if the holder cannot start), so
// a forked session always starts working.
func initialCreateStatus(holderSpawned bool, prompt string) Status {
	if holderSpawned && prompt != "" {
		return StatusWorking
	}
	return StatusIdle
}

func (m *Manager) Create(name, projectPath, prompt string, worktree bool, opts ...CreateOpts) (*Session, error) {
	pn := ProviderClaude
	model := ""
	fullAuto := false
	customSystemPrompt := ""
	parentSessionID := ""
	roleTemplate := ""
	ephemeral := false
	var ephemeralTimeoutSeconds *int
	automationID := ""
	createdBySessionID := ""
	autoName := false
	autoStop := false
	if len(opts) > 0 {
		if opts[0].Provider != "" {
			pn = opts[0].Provider
		}
		model = opts[0].Model
		fullAuto = opts[0].FullAuto
		customSystemPrompt = opts[0].SystemPrompt
		parentSessionID = opts[0].ParentSessionID
		roleTemplate = opts[0].RoleTemplate
		ephemeral = opts[0].Ephemeral
		ephemeralTimeoutSeconds = opts[0].EphemeralTimeoutSeconds
		automationID = opts[0].AutomationID
		autoStop = opts[0].AutoStop
		autoName = opts[0].AutoName
		createdBySessionID = opts[0].CreatedBySessionID
	}

	// Validate parent session exists when creating a sub-session
	if parentSessionID != "" {
		if _, err := m.Get(parentSessionID); err != nil {
			return nil, fmt.Errorf("parent session %s not found", parentSessionID)
		}
	}

	// Resolve default model from config if not explicitly specified
	if model == "" {
		switch pn {
		case ProviderClaude:
			model = m.claudeDefaultModel
		case ProviderCodex:
			if m.codexDefaultModel != "" {
				model = m.codexDefaultModel
			} else {
				model = ReadCodexDefaultModel()
			}
		case ProviderCursor:
			model = m.cursorDefaultModel
		}
	}

	provider := m.getProvider(pn)

	id, err := newSessionID()
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}

	// If no projectPath was supplied, create a workspace directory for this session
	if projectPath == "" {
		workspaceDir, err := db.WorkspaceDir(id)
		if err != nil {
			return nil, fmt.Errorf("create workspace dir: %w", err)
		}
		projectPath = workspaceDir
	}

	// Generate MCP config for this session
	mcpConfigPath, err := provider.SetupMCP(id, m.apiPort)
	if err != nil {
		return nil, fmt.Errorf("write mcp config: %w", err)
	}

	effectiveSystemPrompt := m.buildEffectiveSystemPrompt(customSystemPrompt)

	// Start stream process
	streamOpts := StreamOpts{
		SessionID:     id,
		ProjectPath:   projectPath,
		MCPConfigPath: mcpConfigPath,
		SystemPrompt:  effectiveSystemPrompt,
		Resume:        false,
		Worktree:      worktree,
		Model:         model,
		FullAuto:      fullAuto,
	}
	streamOpts.APIPort = m.apiPort
	var sp *HolderStreamProcess
	switch {
	case provider.IsOneShot() && prompt == "":
		// One-shot exec providers (Codex/Cursor) require a prompt to run. If the
		// caller did not supply one at create time, defer spawning the holder
		// until the first send arrives — otherwise the CLI would start with no
		// input, exit immediately, and put the session into an unrecoverable
		// loop. See issue #643.
		m.logger.Info("deferring holder spawn for one-shot provider with empty initial prompt",
			"sessionId", id, "provider", pn)
		sp = nil
	case provider.IsOneShot():
		// One-shot exec providers (Codex/Cursor): pass the initial prompt as a
		// command-line positional argument rather than via stdin. The CLI exits
		// after producing the response.
		streamOpts.InitialPrompt = prompt
		hsp, err := m.startHolder(streamOpts, provider)
		if err != nil {
			return nil, fmt.Errorf("start stream process: %w", err)
		}
		// Record the user message in the stream for UI display
		hsp.recordUserMessage(prompt)
		sp = hsp
	default:
		hsp, err := m.startHolder(streamOpts, provider)
		if err != nil {
			return nil, fmt.Errorf("start stream process: %w", err)
		}
		// Send initial prompt via stream process (stdin for Claude)
		if prompt != "" {
			if err := hsp.Send(prompt); err != nil {
				return nil, fmt.Errorf("send initial prompt: %w", err)
			}
		}
		sp = hsp
	}
	now := time.Now()
	sessionType := TypeWorker
	if ephemeral {
		sessionType = TypeEphemeral
	}
	s := &Session{
		ID:                      id,
		Name:                    name,
		ProjectPath:             projectPath,
		InitialPrompt:           prompt,
		SystemPrompt:            customSystemPrompt,
		Status:                  initialCreateStatus(sp != nil, prompt),
		Type:                    sessionType,
		Provider:                pn,
		Model:                   model,
		ParentSessionID:         parentSessionID,
		RoleTemplate:            roleTemplate,
		AutomationID:            automationID,
		CreatedBySessionID:      createdBySessionID,
		EphemeralTimeoutSeconds: ephemeralTimeoutSeconds,
		CreatedAt:               now,
		UpdatedAt:               now,
	}

	holderPID := 0
	if sp != nil {
		holderPID = sp.HolderPID()
	}
	s.NameSource = NameSourceManual
	if autoName {
		s.NameSource = NameSourceDefault
	}
	if _, err := m.db.Exec(
		`INSERT INTO sessions (id, name, name_source, project_path, initial_prompt, tmux_session, status, type, output_mode, provider, model, system_prompt, parent_session_id, role_template, automation_id, created_by_session_id, holder_pid, ephemeral_timeout_seconds, completion_report, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.NameSource, s.ProjectPath, s.InitialPrompt, "", string(s.Status), string(s.Type), "stream", string(s.Provider), s.Model, s.SystemPrompt, s.ParentSessionID, s.RoleTemplate, s.AutomationID, s.CreatedBySessionID, holderPID, s.EphemeralTimeoutSeconds, s.CompletionReport, s.CreatedAt, s.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert session: %w", err)
	}

	// Automation sessions (and AutoStop sessions) stop themselves once their
	// initial turn is done.
	if (automationID != "" || autoStop) && sp != nil {
		m.armAutoStop(id)
	}

	// Wire callbacks and start the read loop only after the session row exists.
	// The turn-complete callback writes status = idle via UpdateStatus, which
	// would silently affect zero rows (leaving the session stuck in "working")
	// if the CLI finished its first turn before the INSERT landed. See #708.
	if sp != nil {
		m.wireSessionIDCallback(id, sp)
		sp.StartReadLoop()
		m.streamMu.Lock()
		m.streamProcesses[id] = sp
		m.streamMu.Unlock()
	}

	// Start ephemeral timeout goroutine if applicable
	if ephemeral && ephemeralTimeoutSeconds != nil && *ephemeralTimeoutSeconds > 0 {
		m.startEphemeralTimeout(s.ID, s.ParentSessionID, time.Duration(*ephemeralTimeoutSeconds)*time.Second)
	}

	// The initial prompt is the first user message: auto-title from it.
	if autoName && prompt != "" {
		m.maybeStartAutoTitle(s.ID, prompt)
	}

	return s, nil
}

// startEphemeralTimeout launches a goroutine that waits for the given duration,
// then checks if the session is still active (working/idle) and archives it if so.
// If the session has a parent, a notification is sent to the parent via SendKeys.
// The returned cancel func (also stored in m.ephemeralCancels) can be used to
// terminate the goroutine early when the session is manually stopped/deleted.
func (m *Manager) startEphemeralTimeout(sessionID, parentSessionID string, timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)

	m.ephemeralCancelsMu.Lock()
	m.ephemeralCancels[sessionID] = cancel
	m.ephemeralCancelsMu.Unlock()

	go func() {
		defer func() {
			cancel()
			m.ephemeralCancelsMu.Lock()
			delete(m.ephemeralCancels, sessionID)
			m.ephemeralCancelsMu.Unlock()
		}()

		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				// Timer fired normally — proceed to archive
			} else {
				// Cancelled externally (manual stop/delete/archive)
				m.logger.Info("ephemeral timeout goroutine cancelled",
					"sessionId", sessionID)
				return
			}
		}

		s, err := m.Get(sessionID)
		if err != nil {
			m.logger.Warn("ephemeral timeout: session not found", "sessionId", sessionID, "error", err)
			return
		}

		// Only archive if still in an active state
		if s.Status != StatusWorking && s.Status != StatusIdle {
			m.logger.Info("ephemeral timeout: session already in terminal state, skipping",
				"sessionId", sessionID, "status", s.Status)
			return
		}

		// Stop the stream process and archive (atomically update status + holder_pid in one query)
		m.stopStreamProcess(sessionID)
		if err := m.UpdateStatusWithHolderPIDClear(sessionID, StatusArchived); err != nil {
			m.logger.Error("ephemeral timeout: failed to archive session",
				"sessionId", sessionID, "error", err)
			return
		}

		m.logger.Info("ephemeral session archived due to timeout",
			"sessionId", sessionID, "timeout", timeout)

		// Notify parent session if exists
		if parentSessionID != "" {
			msg := fmt.Sprintf("[system] Ephemeral session %s has been archived due to timeout (%s).", sessionID, timeout)
			if err := m.SendKeys(parentSessionID, msg); err != nil {
				m.logger.Warn("ephemeral timeout: failed to notify parent session",
					"sessionId", sessionID, "parentSessionId", parentSessionID, "error", err)
			}
		}
	}()
}

// cancelEphemeralTimeout cancels the ephemeral timeout goroutine for the given session,
// if one is active. This should be called when a session is manually stopped or deleted.
func (m *Manager) cancelEphemeralTimeout(sessionID string) {
	m.ephemeralCancelsMu.Lock()
	cancel, ok := m.ephemeralCancels[sessionID]
	m.ephemeralCancelsMu.Unlock()
	if ok {
		cancel()
	}
}

// UpdateStatusWithHolderPIDClear updates the session status and clears holder_pid atomically.
func (m *Manager) UpdateStatusWithHolderPIDClear(id string, status Status) error {
	now := time.Now()
	_, err := m.db.Exec("UPDATE sessions SET "+turnCompletedSet+", status = ?, holder_pid = 0, updated_at = ? WHERE id = ?", turnCompletedArgs(status, now, string(status), now, id)...)
	if err == nil {
		m.fireStatusChange(id, status, "")
	}
	return err
}

func (m *Manager) List() ([]Session, error) {
	rows, err := m.db.Query(
		`SELECT id, name, name_source, project_path, initial_prompt, system_prompt, status, type, provider, cli_session_id, model, pending_model, parent_session_id, role_template, automation_id, created_by_session_id, current_task, goal, goals, last_error, holder_pid, clear_offset, conversation_started, ephemeral_timeout_seconds, completion_report, (last_turn_completed_at > last_read_at), created_at, updated_at
		 FROM sessions ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
	}
	defer rows.Close()

	var sessions []Session
	for rows.Next() {
		var s Session
		var status string
		var sessionType string
		var providerStr string
		var prompt, systemPrompt, parentSessionID, roleTemplate, automationID, currentTask, goal, goalsJSON, lastError, completionReport sql.NullString
		var createdBy string
		var conversationStartedInt int
		var ephemeralTimeoutSeconds sql.NullInt64
		if err := rows.Scan(&s.ID, &s.Name, &s.NameSource, &s.ProjectPath, &prompt, &systemPrompt, &status, &sessionType, &providerStr, &s.CliSessionID, &s.Model, &s.PendingModel, &parentSessionID, &roleTemplate, &automationID, &createdBy, &currentTask, &goal, &goalsJSON, &lastError, &s.HolderPID, &s.ClearOffset, &conversationStartedInt, &ephemeralTimeoutSeconds, &completionReport, &s.Unread, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		s.ConversationStarted = conversationStartedInt != 0
		s.Status = Status(status)
		s.Type = SessionType(sessionType)
		s.Provider = ProviderName(providerStr)
		if s.Provider == "" {
			s.Provider = ProviderClaude
		}
		if prompt.Valid {
			s.InitialPrompt = prompt.String
		}
		if systemPrompt.Valid {
			s.SystemPrompt = systemPrompt.String
		}
		if parentSessionID.Valid {
			s.ParentSessionID = parentSessionID.String
		}
		if roleTemplate.Valid {
			s.RoleTemplate = roleTemplate.String
		}
		if automationID.Valid {
			s.AutomationID = automationID.String
		}
		s.CreatedBySessionID = createdBy
		if currentTask.Valid {
			s.CurrentTask = currentTask.String
		}
		if goal.Valid {
			s.Goal = goal.String
		}
		if goalsJSON.Valid {
			s.Goals = ParseGoalStack(goalsJSON.String)
		}
		if lastError.Valid {
			s.LastError = lastError.String
		}
		if ephemeralTimeoutSeconds.Valid {
			v := int(ephemeralTimeoutSeconds.Int64)
			s.EphemeralTimeoutSeconds = &v
		}
		if completionReport.Valid {
			v := completionReport.String
			s.CompletionReport = &v
		}

		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

// ErrSessionNotFound is returned (wrapped) by Get when the id is unknown.
var ErrSessionNotFound = errors.New("session not found")

func (m *Manager) Get(id string) (*Session, error) {
	var s Session
	var status string
	var sessionType string
	var providerStr string
	var prompt, systemPrompt, parentSessionID, roleTemplate, automationID, currentTask, goal, goalsJSON, lastError, completionReport sql.NullString
	var createdBy string
	var conversationStartedInt int
	var ephemeralTimeoutSeconds sql.NullInt64
	err := m.db.QueryRow(
		`SELECT id, name, name_source, project_path, initial_prompt, system_prompt, status, type, provider, cli_session_id, model, pending_model, parent_session_id, role_template, automation_id, created_by_session_id, current_task, goal, goals, last_error, holder_pid, clear_offset, conversation_started, ephemeral_timeout_seconds, completion_report, (last_turn_completed_at > last_read_at), created_at, updated_at
		 FROM sessions WHERE id = ?`, id,
	).Scan(&s.ID, &s.Name, &s.NameSource, &s.ProjectPath, &prompt, &systemPrompt, &status, &sessionType, &providerStr, &s.CliSessionID, &s.Model, &s.PendingModel, &parentSessionID, &roleTemplate, &automationID, &createdBy, &currentTask, &goal, &goalsJSON, &lastError, &s.HolderPID, &s.ClearOffset, &conversationStartedInt, &ephemeralTimeoutSeconds, &completionReport, &s.Unread, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("query session: %w", err)
	}
	s.ConversationStarted = conversationStartedInt != 0
	s.Status = Status(status)
	s.Type = SessionType(sessionType)
	s.Provider = ProviderName(providerStr)
	if s.Provider == "" {
		s.Provider = ProviderClaude
	}
	if prompt.Valid {
		s.InitialPrompt = prompt.String
	}
	if systemPrompt.Valid {
		s.SystemPrompt = systemPrompt.String
	}
	if parentSessionID.Valid {
		s.ParentSessionID = parentSessionID.String
	}
	if roleTemplate.Valid {
		s.RoleTemplate = roleTemplate.String
	}
	if automationID.Valid {
		s.AutomationID = automationID.String
	}
	s.CreatedBySessionID = createdBy
	if currentTask.Valid {
		s.CurrentTask = currentTask.String
	}
	if goal.Valid {
		s.Goal = goal.String
	}
	if goalsJSON.Valid {
		s.Goals = ParseGoalStack(goalsJSON.String)
	}
	if lastError.Valid {
		s.LastError = lastError.String
	}
	if ephemeralTimeoutSeconds.Valid {
		v := int(ephemeralTimeoutSeconds.Int64)
		s.EphemeralTimeoutSeconds = &v
	}
	if completionReport.Valid {
		v := completionReport.String
		s.CompletionReport = &v
	}
	return &s, nil
}

// Duplicate creates a new session by copying configuration from an existing session.
// It copies Name (with " (copy)" suffix), ProjectPath, Provider, and Model.
// It does NOT copy InitialPrompt, Status, CurrentTask, Goal, Goals, or CliSessionID.
func (m *Manager) Duplicate(id string) (*Session, error) {
	src, err := m.Get(id)
	if err != nil {
		return nil, err
	}

	newName := src.Name + " (copy)"
	return m.Create(newName, src.ProjectPath, "", false, CreateOpts{
		Provider:     src.Provider,
		Model:        src.Model,
		SystemPrompt: src.SystemPrompt,
		RoleTemplate: src.RoleTemplate,
	})
}

// forkSystemReminder is appended to the system prompt when forking a session to
// signal that the conversation is a fork and Claude should focus on the new direction.
const forkSystemReminder = "この会話は親セッションからフォークされました。親の作業内容は参考情報として利用できますが、これから指示する新しい内容に集中してください。"

// Fork creates a new session by forking an existing session's conversation history.
// It copies the stream JSONL file and starts a new CLI process with --resume --fork-session.
// initialPrompt is required and must be non-empty.
func (m *Manager) Fork(id string, preserveContext bool, initialPrompt string) (*Session, error) {
	if strings.TrimSpace(initialPrompt) == "" {
		return nil, fmt.Errorf("initialPrompt is required for fork")
	}
	src, err := m.Get(id)
	if err != nil {
		return nil, err
	}

	provider := m.getProvider(src.Provider)

	newID, err := newSessionID()
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}

	var cliSessionID string
	if preserveContext {
		// Read the CLI session ID from the source session's stream file
		cliSessionID = src.CliSessionID
		if cliSessionID == "" {
			cliSessionID = ReadCLISessionID(id, provider, src.ClearOffset)
		}
		if cliSessionID == "" {
			return nil, fmt.Errorf("cannot fork: source session has no CLI session ID")
		}

		// Copy stream JSONL file from source to new session
		streamsDir, err := db.StreamsDir()
		if err != nil {
			return nil, fmt.Errorf("get streams dir: %w", err)
		}
		srcPath := filepath.Join(streamsDir, id+".jsonl")
		dstPath := filepath.Join(streamsDir, newID+".jsonl")
		if err := copyFile(srcPath, dstPath); err != nil {
			return nil, fmt.Errorf("copy stream file: %w", err)
		}
	}

	// Generate MCP config for new session
	mcpConfigPath, err := provider.SetupMCP(newID, m.apiPort)
	if err != nil {
		return nil, fmt.Errorf("write mcp config: %w", err)
	}

	effectiveSystemPrompt := m.buildEffectiveSystemPrompt(src.SystemPrompt)
	effectiveSystemPrompt += "\n\n" + forkSystemReminder

	// For one-shot providers (Codex, Cursor), pass initialPrompt as command-line argument via StreamOpts.
	// For Claude, the prompt is sent via stdin after the holder starts.
	streamOptsInitialPrompt := ""
	if provider.IsOneShot() {
		streamOptsInitialPrompt = initialPrompt
	}

	// Start new CLI process via holder
	sp, err := StartHolderStreamProcess(StreamOpts{
		SessionID:     newID,
		ProjectPath:   src.ProjectPath,
		MCPConfigPath: mcpConfigPath,
		SystemPrompt:  effectiveSystemPrompt,
		Resume:        preserveContext,
		ForkSession:   preserveContext,
		CLISessionID:  cliSessionID,
		Model:         src.Model,
		APIPort:       m.apiPort,
		InitialPrompt: streamOptsInitialPrompt,
	}, provider)
	if err != nil {
		return nil, fmt.Errorf("start stream process: %w", err)
	}

	// For non-one-shot providers (Claude), send the initial prompt via stdin.
	if !provider.IsOneShot() {
		if err := sp.Send(initialPrompt); err != nil {
			return nil, fmt.Errorf("send initial prompt: %w", err)
		}
	}

	now := time.Now()
	newName := src.Name + " (fork)"
	s := &Session{
		ID:              newID,
		Name:            newName,
		ProjectPath:     src.ProjectPath,
		InitialPrompt:   initialPrompt,
		SystemPrompt:    src.SystemPrompt,
		Status:          initialCreateStatus(sp != nil, initialPrompt),
		Type:            TypeWorker,
		Provider:        src.Provider,
		Model:           src.Model,
		ParentSessionID: id,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if _, err := m.db.Exec(
		`INSERT INTO sessions (id, name, project_path, initial_prompt, tmux_session, status, type, output_mode, provider, model, system_prompt, parent_session_id, holder_pid, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.ProjectPath, s.InitialPrompt, "", string(s.Status), string(s.Type), "stream", string(s.Provider), s.Model, s.SystemPrompt, s.ParentSessionID, sp.HolderPID(), s.CreatedAt, s.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert session: %w", err)
	}

	// Wire callbacks and start the read loop only after the session row exists,
	// so the turn-complete callback's UPDATE cannot race the INSERT. Same
	// ordering as Create. See #708.
	m.wireSessionIDCallback(newID, sp)
	sp.StartReadLoop()
	m.streamMu.Lock()
	m.streamProcesses[newID] = sp
	m.streamMu.Unlock()

	return s, nil
}

// copyFile copies the contents of src to dst.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // no stream file to copy is OK
		}
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := out.ReadFrom(in); err != nil {
		return err
	}
	return nil
}

func (m *Manager) Stop(id string) error {
	_, err := m.Get(id)
	if err != nil {
		return err
	}

	// Cancel ephemeral timeout goroutine if active
	m.cancelEphemeralTimeout(id)
	m.disarmAutoStop(id)

	// Stop stream process if exists
	m.stopStreamProcess(id)

	_, err = m.db.Exec("UPDATE sessions SET status = ?, holder_pid = 0, updated_at = ? WHERE id = ?", string(StatusPaused), time.Now(), id)
	if err == nil {
		m.fireSessionEnd(id)
	}
	return err
}

func (m *Manager) Delete(id string) error {
	_, err := m.Get(id)
	if err != nil {
		return err
	}

	// Mark the session as being deleted BEFORE killing processes.
	// This prevents RecoverStreamProcesses and SendKeysWithImages from spawning
	// a new holder in the window between killing the old holder and removing the DB record.
	m.deletingMu.Lock()
	m.deletingSet[id] = struct{}{}
	m.deletingMu.Unlock()
	defer func() {
		m.deletingMu.Lock()
		delete(m.deletingSet, id)
		m.deletingMu.Unlock()
	}()

	// Cancel ephemeral timeout goroutine if active
	m.cancelEphemeralTimeout(id)
	m.disarmAutoStop(id)

	// Stop stream process if exists
	m.stopStreamProcess(id)

	// Kill holder process via DB holder_pid even if not in streamProcesses map
	// (e.g. after server restart, the map may not have the entry)
	//
	// ⚠️ CRITICAL: holder の graceful shutdown は SIGTERM でのみ動作する。
	// holder は SIGTERM を受けると stdin.Close() を実行し、子プロセスの claude CLI が
	// stdin EOF で正常終了する。SIGKILL を使うと stdin.Close() が実行されず、
	// claude CLI が孤児化して external process として残留する。
	// この問題は #441, #472, #502, #529, #569, #574 と6回再発している。
	// 修正時は holder.go の SIGTERM ハンドラとの整合性を必ず確認すること。
	//
	// プロセスグループ単位で kill することで、holder が SIGKILL されても
	// 子プロセス (claude CLI) も確実に終了する。holder は Setsid: true で起動されるため
	// holder の PID = PGID になっており、-PID でグループ全体を kill できる。
	// See: https://github.com/myuon/agmux/issues/574
	var holderPID int
	if err := m.db.QueryRow("SELECT holder_pid FROM sessions WHERE id = ?", id).Scan(&holderPID); err == nil {
		if holderPID > 0 && IsHolderAlive(holderPID) {
			// Send SIGTERM to the entire process group so claude CLI also receives the signal
			syscall.Kill(-holderPID, syscall.SIGTERM)
			// Wait up to 3 seconds for graceful termination
			waitForProcessExit(holderPID, 3*time.Second, 100*time.Millisecond)
			if !IsHolderAlive(holderPID) {
				m.logger.Info("terminated process group via SIGTERM", "sessionId", id, "holderPid", holderPID)
			} else {
				// Fallback: kill the entire process group with SIGKILL
				syscall.Kill(-holderPID, syscall.SIGKILL)
				waitForProcessExit(holderPID, 3*time.Second, 100*time.Millisecond)
				m.logger.Info("killed process group via SIGKILL (SIGTERM fallback)", "sessionId", id, "holderPid", holderPID)
			}
		}
	}

	// Detach child sessions so they become top-level instead of orphaned
	if _, err := m.db.Exec("UPDATE sessions SET parent_session_id = NULL WHERE parent_session_id = ?", id); err != nil {
		return fmt.Errorf("detach child sessions: %w", err)
	}

	_, err = m.db.Exec("DELETE FROM sessions WHERE id = ?", id)
	if err != nil {
		return err
	}
	m.fireSessionEnd(id)
	// Drop background task rows for the deleted session.
	if m.backgroundTasks != nil {
		if err := m.backgroundTasks.ClearSession(id); err != nil {
			m.logger.Warn("failed to clear background tasks on delete", "sessionId", id, "error", err)
		}
	}
	return nil
}

// wireSessionIDCallback sets up the onSessionID callback on a stream process
// so that when the CLI session ID is captured, it gets persisted to the DB.
// It also wires periodic notification for background task tracking.
func (m *Manager) wireSessionIDCallback(sessionID string, sp *HolderStreamProcess) {
	m.wireNotifyCallback(sp)
	sp.SetOnSessionID(func(cliSessionID string) {
		if err := m.UpdateCliSessionID(sessionID, cliSessionID); err != nil {
			m.logger.Error("failed to persist cli session id", "sessionId", sessionID, "cliSessionId", cliSessionID, "error", err)
		}
	})
	sp.SetOnModel(func(model string) {
		if err := m.UpdateModel(sessionID, model); err != nil {
			m.logger.Error("failed to persist model name", "sessionId", sessionID, "model", model, "error", err)
		} else {
			m.logger.Info("model name captured from stream", "sessionId", sessionID, "model", model)
		}
	})
	contextUsageUpstream := m.onContextUsage
	sp.SetOnContextUsage(func(sid string, contextTokens, contextWindow int64) {
		if contextUsageUpstream != nil {
			contextUsageUpstream(sid, contextTokens, contextWindow)
		}
	})
	// Wrap onNewLines so we can update the background_tasks DB table per line.
	bgStore := m.backgroundTasks
	upstream := m.onNewLines
	loginHook := m.onClaudeLoginRequired
	isClaude := sp.ProviderName() == ProviderClaude
	sp.SetOnNewLines(func(sid string, newLines []string, total int) {
		if loginHook != nil && isClaude {
			for _, line := range newLines {
				if ok, reason := claudeauth.ResultLineIndicatesLoginRequired([]byte(line)); ok {
					m.logger.Warn("claude CLI reported a lost login", "sessionId", sid)
					loginHook(sid, reason)
					break
				}
			}
		}
		if bgStore != nil {
			for _, line := range newLines {
				if err := bgStore.ApplyLine(sid, []byte(line)); err != nil {
					m.logger.Warn("background task apply line failed", "sessionId", sid, "error", err)
				}
			}
		}
		if upstream != nil {
			upstream(sid, newLines, total)
		}
	})
	if upstream == nil {
		// Background task DB updates still run via the wrapper above; only the
		// upstream broadcast (e.g. WebSocket relay) is missing.
		m.logger.Info("onNewLines upstream is nil; background task DB updates will still run, but no upstream broadcast is wired", "sessionId", sessionID)
	} else {
		m.logger.Info("onNewLines callback set for session", "sessionId", sessionID)
	}
	sp.SetOnTurnStart(func(sid string) {
		// A turn the CLI started on its own (no SendKeys) after the previous
		// turn ended: put an idle session back to working so the status is
		// right and a pending automation auto-stop does not kill it mid-turn.
		if changed, err := m.markWorkingIfIdle(sid); err != nil {
			m.logger.Error("failed to update status on turn start", "sessionId", sid, "error", err)
		} else if changed {
			m.logger.Info("turn started by the CLI (system/init), setting status to working", "sessionId", sid)
		}
	})
	sp.SetOnTurnComplete(func(sid string) {
		m.logger.Info("turn completed (result event detected), setting status to idle",
			"sessionId", sid,
		)
		updateIdle := m.UpdateStatus
		if m.takeIdleCompactKeepRead(sid) {
			// The turn was an automatic idle compaction (#1007): it must not
			// make the session unread.
			updateIdle = m.updateStatusKeepRead
		}
		if err := updateIdle(sid, StatusIdle); err != nil {
			m.logger.Error("failed to update status after turn complete", "sessionId", sid, "error", err)
		}
		// Mark that at least one full turn has completed so auto-recovery can safely use --resume.
		if err := m.MarkConversationStarted(sid); err != nil {
			m.logger.Error("failed to mark conversation started", "sessionId", sid, "error", err)
		}
		// Apply a model switch reserved during this turn (#715). This runs in
		// a separate goroutine because it restarts the holder, which stops
		// this very read loop. If the user sends the next message before it
		// gets spawnMu, SendKeysWithImages applies the reservation first.
		m.scheduleAutoStop(sid)
		var pending string
		if err := m.db.QueryRow("SELECT pending_model FROM sessions WHERE id = ?", sid).Scan(&pending); err == nil && pending != "" {
			go m.applyPendingModel(sid)
		}
	})
	sp.SetOnTurnFailed(func(sid string) {
		m.clearIdleCompactPending(sid)
		// Only armed (automation) sessions react to a failed turn; for all
		// others the status handling is unchanged.
		if !m.isAutoStopArmed(sid) {
			return
		}
		m.logger.Info("automation turn failed (error result detected), scheduling auto-stop", "sessionId", sid)
		if err := m.UpdateStatus(sid, StatusIdle); err != nil {
			m.logger.Error("failed to update status after failed turn", "sessionId", sid, "error", err)
		}
		m.scheduleAutoStop(sid)
	})
	sp.SetOnHolderRestart(func(sid string, newPID int) {
		m.logger.Info("holder restarted (codex resume), updating holder_pid", "sessionId", sid, "newPid", newPID)
		m.updateHolderPID(sid, newPID)
	})
	sp.SetOnProcessExit(func(sid string, exitErr error) {
		// For one-shot exec providers (Codex/Cursor), exit code 0 is normal —
		// the CLI exits after each prompt. Keep the session running and the
		// stream process in the map so the next message can re-spawn it with
		// --resume + the new prompt as a positional arg.
		if sp.IsOneShot() && exitErr == nil {
			m.logger.Info("one-shot provider exited normally (exit code 0), keeping session running for resume",
				"provider", sp.ProviderName(),
				"sessionId", sid,
			)
			return
		}

		// Exit code 0 means the CLI process exited normally (e.g. turn complete).
		// Transition to idle so the session remains usable; SendKeys will
		// auto-recover by spawning a new holder when the next message arrives.
		if exitErr == nil {
			m.logger.Info("CLI process exited normally (exit code 0), setting status to idle",
				"sessionId", sid,
			)
			if err := m.UpdateStatus(sid, StatusIdle); err != nil {
				m.logger.Error("failed to update status after normal exit", "sessionId", sid, "error", err)
			}
			// Clean up the stream process from the map (holder has exited)
			m.streamMu.Lock()
			delete(m.streamProcesses, sid)
			m.streamMu.Unlock()
			return
		}

		// The holder was already shutting down when the daemon reconnected to
		// it at startup: replace it, as recovery does for a dead holder.
		if sp.wasTerminatingAtRecovery(exitErr) {
			m.logger.Info("recover: reconnected holder was already terminating, starting a new holder",
				"sessionId", sid, "holderPid", sp.HolderPID(), "exitError", exitErr)
			m.streamMu.Lock()
			if m.streamProcesses[sid] == sp {
				delete(m.streamProcesses, sid)
			}
			m.streamMu.Unlock()
			// Separate goroutine: this callback runs on the read loop, and the
			// respawn waits for spawnMu and for the old holder to exit.
			go m.respawnTerminatedHolder(sid, sp.HolderPID(), exitErr)
			return
		}

		errMsg := exitErr.Error()
		m.logger.Warn("process exited unexpectedly, updating status to exited",
			"sessionId", sid,
			"exitError", errMsg,
		)
		if loginHook != nil && isClaude {
			if ok, reason := claudeLoginLostAtExit(sid, errMsg); ok {
				m.logger.Warn("claude CLI exited because its login is gone", "sessionId", sid)
				loginHook(sid, reason)
			}
		}
		if err := m.UpdateStatusWithError(sid, StatusExited, errMsg); err != nil {
			m.logger.Error("failed to update status after process exit", "sessionId", sid, "error", err)
		}
		// Clean up the stream process from the map
		m.streamMu.Lock()
		delete(m.streamProcesses, sid)
		m.streamMu.Unlock()
	})
}

// SetOnClaudeLoginRequired registers the hook fired when a claude session's
// CLI reports a lost login. Must be called before sessions are spawned or
// recovered.
func (m *Manager) SetOnClaudeLoginRequired(fn func(sessionID, reason string)) {
	m.onClaudeLoginRequired = fn
}

// claudeLoginLostAtExit checks the CLI's exit message and its stderr in the
// holder log (only the part written since the CLI was last started).
func claudeLoginLostAtExit(sessionID, exitMsg string) (bool, string) {
	if claudeauth.TextIndicatesLoginRequired(exitMsg) {
		return true, exitMsg
	}
	return claudeauth.HolderLogIndicatesLoginRequired(readHolderLogTail(sessionID, 32<<10))
}

// readHolderLogTail returns up to max bytes from the end of the holder log.
func readHolderLogTail(sessionID string, max int64) string {
	f, err := os.Open(HolderLogPath(sessionID))
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := st.Size() - max
	if off < 0 {
		off = 0
	}
	buf := make([]byte, st.Size()-off)
	n, _ := f.ReadAt(buf, off)
	return string(buf[:n])
}

// IsStreamProcessAlive returns true if a stream process exists and has not exited.
func (m *Manager) IsStreamProcessAlive(id string) bool {
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()
	if !ok {
		return false
	}
	return !sp.IsExited()
}

func (m *Manager) stopStreamProcess(id string) {
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	if ok {
		delete(m.streamProcesses, id)
	}
	m.streamMu.Unlock()
	if ok {
		sp.Stop()
	}
}

// SetNotifyInterval sets the periodic notification interval for background task tracking.
func (m *Manager) SetNotifyInterval(d time.Duration) {
	m.notifyInterval = d
}

// wireNotifyCallback configures the periodic notification on a stream process.
func (m *Manager) wireNotifyCallback(sp *HolderStreamProcess) {
	if m.notifyInterval > 0 {
		sp.SetNotifyInterval(m.notifyInterval)
		sp.SetSendKeysFunc(m.sendKeysSystem)
	}
}

// StopAllStreamProcesses disconnects from all holder processes on server shutdown.
// Unlike the old behavior, holders are NOT killed -- they survive server restart.
// Only the server's socket connections are closed.
func (m *Manager) StopAllStreamProcesses() {
	m.streamMu.Lock()
	processes := make(map[string]*HolderStreamProcess, len(m.streamProcesses))
	maps.Copy(processes, m.streamProcesses)
	m.streamProcesses = make(map[string]*HolderStreamProcess)
	m.streamMu.Unlock()

	dones := make([]<-chan struct{}, 0, len(processes))
	for id, sp := range processes {
		// Just close the socket connection; don't kill the holder. Disconnect
		// marks the close as intentional so the read loop does not fire the
		// process exit callback (which would write status=exited /
		// holder_pid=0 and get the live holder reaped on next startup, #717).
		m.logger.Info("disconnecting from holder (holder stays alive)", "sessionId", id, "holderPid", sp.HolderPID())
		dones = append(dones, sp.Disconnect())
	}

	// Wait briefly for read loops to wind down so nothing touches the DB
	// after shutdown proceeds to close it.
	deadline := time.After(3 * time.Second)
	for _, done := range dones {
		select {
		case <-done:
		case <-deadline:
			m.logger.Warn("timed out waiting for holder read loops to finish on shutdown")
			return
		}
	}
}

// Clear resets the session context by recording a clear offset in the DB
// (the current JSONL file size) instead of truncating the file.
// This preserves the JSONL data on disk while hiding it from the UI.
func (m *Manager) Clear(id string) error {
	_, err := m.Get(id)
	if err != nil {
		return err
	}

	// Get current JSONL file size to use as clear offset
	var clearOffset int64
	streamsDir, err := db.StreamsDir()
	if err == nil {
		streamPath := filepath.Join(streamsDir, id+".jsonl")
		if info, statErr := os.Stat(streamPath); statErr == nil {
			clearOffset = info.Size()
		}
	}

	// Stop the holder process so that the next SendKeys starts a fresh CLI session
	// without the old context (fixes: clear command does not reset Claude's context).
	m.stopStreamProcess(id)

	// Store clear_offset and reset all session state
	_, err = m.db.Exec("UPDATE sessions SET last_error = NULL, current_task = NULL, goal = NULL, goals = '[]', clear_offset = ?, cli_session_id = '', conversation_started = 0, holder_pid = 0, updated_at = ? WHERE id = ?", clearOffset, time.Now(), id)
	if err != nil {
		return err
	}
	// Drop background task rows tied to the cleared portion of the stream.
	if m.backgroundTasks != nil {
		if err := m.backgroundTasks.ClearSession(id); err != nil {
			m.logger.Warn("failed to clear background tasks", "sessionId", id, "error", err)
		}
	}
	return nil
}

func (m *Manager) SendKeys(id string, text string) error {
	return m.SendKeysWithImages(id, text, nil)
}

func (m *Manager) SendKeysWithImages(id string, text string, images []ImageData) error {
	// A message from outside means someone is using the session: it is no
	// longer subject to automation auto-stop.
	m.disarmAutoStop(id)
	// Its next turn is no longer only an idle compaction.
	m.clearIdleCompactPending(id)
	if err := m.sendKeysWithImages(id, text, images); err != nil {
		return err
	}
	// First user message of a session still waiting for an auto-title (#770).
	m.maybeStartAutoTitle(id, text)
	return nil
}

// sendKeysSystem sends a message generated by agmux itself (periodic
// background-task notification). Unlike SendKeys it does not disarm auto-stop.
func (m *Manager) sendKeysSystem(id string, text string) error {
	return m.sendKeysWithImages(id, text, nil)
}

func (m *Manager) sendKeysWithImages(id string, text string, images []ImageData) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}

	// Reject if Delete() is in progress for this session.
	m.deletingMu.Lock()
	_, isDeleting := m.deletingSet[id]
	m.deletingMu.Unlock()
	if isDeleting {
		return fmt.Errorf("session %s is being deleted", id)
	}

	// Hold spawnMu for the entire check-and-spawn block to prevent duplicate holders
	// when concurrent goroutines both see no active stream process and both try to spawn.
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()

	// Re-check deletingSet after acquiring spawnMu to close the TOCTOU window:
	// Delete() may have set the session as deleting between the first check above
	// and the acquisition of spawnMu.
	m.deletingMu.Lock()
	_, isDeleting = m.deletingSet[id]
	m.deletingMu.Unlock()
	if isDeleting {
		return fmt.Errorf("session %s is being deleted", id)
	}

	// Apply a model switch reserved during the previous turn before sending,
	// in case the message arrives before the turn-complete callback's
	// applyPendingModel got spawnMu (or the turn completed while the server
	// was down). Re-read the session under spawnMu since the reservation may
	// have been applied/changed after the Get above (#715).
	if fresh, err := m.Get(id); err == nil {
		s = fresh
		if s.PendingModel != "" && !isTurnInProgress(s.Status) {
			if err := m.applyPendingModelLocked(s); err != nil {
				m.logger.Error("failed to apply pending model before send", "sessionId", id, "error", err)
			}
			if fresh, err := m.Get(id); err == nil {
				s = fresh
			}
		}
	}

	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()
	if !ok {
		// Auto-recover: restart stream process via holder after server restart
		provider := m.getProvider(s.Provider)
		mcpPath, _ := provider.SetupMCP(s.ID, m.apiPort)
		// Prefer DB-stored cli_session_id; fall back to JSONL file scan
		cliSessionID := s.CliSessionID
		if cliSessionID == "" {
			cliSessionID = ReadCLISessionID(s.ID, provider, s.ClearOffset)
		}

		// Only resume if a conversation turn has actually completed. A CLI
		// session_id can be written to the JSONL by the SessionStart hook
		// before the first turn finishes — for sessions created via the CLI
		// and not yet replied to, the conversation file
		// (~/.claude/projects/.../<id>.jsonl) does not exist yet, so
		// `--resume <id>` would fail with "No conversation found with session
		// ID: <uuid>" and the holder would loop. See issue #629.
		canResume := s.ConversationStarted

		effectiveSP := m.buildEffectiveSystemPrompt(s.SystemPrompt)

		// A live holder may exist even though this Manager has no stream
		// process for it: e.g. this Manager lives in a short-lived CLI
		// process (`agmux session send` fallback), or the holder was spawned
		// by another process. That holder may be in the middle of a turn
		// (running tools / subagents), so it must NOT be killed. Attach to it
		// and send the message over its socket instead; the CLI queues a
		// user message written mid-turn as the next input.
		if adopted := m.adoptLiveHolder(s, provider, StreamOpts{
			SessionID:     s.ID,
			ProjectPath:   s.ProjectPath,
			MCPConfigPath: mcpPath,
			SystemPrompt:  effectiveSP,
			Resume:        canResume,
			CLISessionID:  cliSessionID,
			Model:         s.Model,
			APIPort:       m.apiPort,
			ClearOffset:   s.ClearOffset,
		}); adopted != nil {
			return adopted.SendWithImages(text, images)
		}

		if provider.IsOneShot() && cliSessionID != "" && canResume {
			// For one-shot exec providers (Codex/Cursor), start resume directly
			// with the prompt as a positional arg.
			m.killStaleHolder(id)
			hsp, err := StartHolderStreamProcess(
				buildOneShotResumeOpts(s, text, mcpPath, effectiveSP, cliSessionID, m.apiPort),
				provider,
			)
			if err != nil {
				return fmt.Errorf("restart stream process: %w", err)
			}
			hsp.recordUserMessage(text)
			sp = hsp
			m.wireSessionIDCallback(id, sp)
			sp.StartReadLoop()
			m.streamMu.Lock()
			m.streamProcesses[id] = sp
			m.streamMu.Unlock()
			m.recordRespawnedHolder(id, hsp.HolderPID())
			return nil
		}

		if provider.IsOneShot() {
			// First send for a one-shot session that was created without an
			// initial prompt (or that never completed a turn): spawn the holder
			// now with the user's message as the positional prompt. Spawning
			// with no prompt would cause Codex/Cursor to exit immediately.
			// See issue #643.
			m.killStaleHolder(id)
			hsp, err := StartHolderStreamProcess(
				buildOneShotFirstSendOpts(s, text, mcpPath, effectiveSP, m.apiPort),
				provider,
			)
			if err != nil {
				return fmt.Errorf("start stream process: %w", err)
			}
			hsp.recordUserMessage(text)
			sp = hsp
			m.wireSessionIDCallback(id, sp)
			sp.StartReadLoop()
			m.streamMu.Lock()
			m.streamProcesses[id] = sp
			m.streamMu.Unlock()
			m.recordRespawnedHolder(id, hsp.HolderPID())
			return nil
		}

		if err := checkResumableTranscript(provider, s.ProjectPath, cliSessionID, canResume); err != nil {
			return fmt.Errorf("session %s: cannot resume conversation: %w", id, err)
		}

		m.killStaleHolder(id)
		hsp, err := m.startHolder(StreamOpts{
			SessionID:     s.ID,
			ProjectPath:   s.ProjectPath,
			MCPConfigPath: mcpPath,
			SystemPrompt:  effectiveSP,
			Resume:        canResume,
			CLISessionID:  cliSessionID,
			Model:         s.Model,
			APIPort:       m.apiPort,
			ClearOffset:   s.ClearOffset,
		}, provider)
		if err != nil {
			return fmt.Errorf("restart stream process: %w", err)
		}
		sp = hsp
		m.wireSessionIDCallback(id, sp)
		sp.StartReadLoop()
		m.streamMu.Lock()
		m.streamProcesses[id] = sp
		m.streamMu.Unlock()
		m.recordRespawnedHolder(id, hsp.HolderPID())
	}
	return sp.SendWithImages(text, images)
}

// GetStreamLines returns the last N lines from the stream process memory,
// falling back to file if no active process (e.g. after server restart).
// Also returns the total line count so callers can use it as a cursor for delta fetches.
func (m *Manager) GetStreamLines(id string, limit int) ([]string, int, error) {
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()

	if ok {
		total := sp.TotalLines()
		return sp.GetLines(limit), total, nil
	}

	// Get clear_offset from DB
	s, err := m.Get(id)
	if err != nil {
		return nil, 0, err
	}

	// Fallback: read all lines from file, then truncate to limit
	allLines, err := m.readStreamFile(id, 0, s.ClearOffset, m.getProvider(s.Provider))
	if err != nil {
		return nil, 0, err
	}
	total := len(allLines)
	if limit > 0 && len(allLines) > limit {
		allLines = allLines[len(allLines)-limit:]
	}
	return allLines, total, nil
}

// readStreamFile reads the session's raw JSONL file. When p is non-nil each
// line is normalized by the provider, the same as the live path
// (HolderStreamProcess) does on load, so e.g. Codex events of an exited
// session are returned in the Claude-compatible form the frontend renders.
func (m *Manager) readStreamFile(id string, limit int, clearOffset int64, p Provider) ([]string, error) {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return nil, err
	}

	path := filepath.Join(streamsDir, id+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return []string{}, nil
	}
	defer f.Close()

	// Seek past the clear offset so only post-clear content is read
	if clearOffset > 0 {
		if _, err := f.Seek(clearOffset, io.SeekStart); err != nil {
			return []string{}, nil
		}
	}

	var lines []string
	// Oversized lines become the holder's replacement line (one line per
	// original line, so cursors stay consistent with the live path).
	reader := NewStreamLineReader(f, id, "stream-file:history")
	for {
		b, _, err := reader.Next()
		if err != nil {
			break
		}
		// Skip transient lines (stream_event, thinking_tokens): the raw JSONL
		// file contains everything the holder wrote, but history readers must
		// apply the same filter as the live path (HolderStreamProcess).
		for _, nl := range normalizeFileLine(p, b) {
			lines = append(lines, string(nl))
		}
	}

	if limit > 0 && len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines, nil
}

// GetStreamLinesAfter returns lines added after the given index and the current total.
func (m *Manager) GetStreamLinesAfter(id string, after int) ([]string, int, error) {
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()

	if ok {
		lines, total := sp.GetLinesAfter(after)
		return lines, total, nil
	}

	// Get clear_offset from DB
	s, err := m.Get(id)
	if err != nil {
		return nil, 0, err
	}

	// Fallback: read from file
	lines, err := m.readStreamFileAfter(id, after, s.ClearOffset, m.getProvider(s.Provider))
	if err != nil {
		return nil, 0, err
	}
	total := after + len(lines)
	return lines, total, nil
}

// PageLinesBefore returns the slice of lines in [max(0, before-limit), before)
// and the start index of that page. before is clamped to [0, len(lines)];
// limit <= 0 means "everything before the cursor". The returned slice aliases
// lines, so callers that hold locks must copy it.
func PageLinesBefore(lines []string, before, limit int) ([]string, int) {
	if before > len(lines) {
		before = len(lines)
	}
	if before < 0 {
		before = 0
	}
	start := 0
	if limit > 0 && before-limit > 0 {
		start = before - limit
	}
	return lines[start:before], start
}

// GetStreamLinesBefore returns up to limit lines preceding the given index
// (used for paging older history), the start index of the returned page and
// the current total line count.
func (m *Manager) GetStreamLinesBefore(id string, before, limit int) ([]string, int, int, error) {
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[id]
	m.streamMu.Unlock()

	if ok {
		lines, start, total := sp.GetLinesBefore(before, limit)
		return lines, start, total, nil
	}

	s, err := m.Get(id)
	if err != nil {
		return nil, 0, 0, err
	}
	allLines, err := m.readStreamFile(id, 0, s.ClearOffset, m.getProvider(s.Provider))
	if err != nil {
		return nil, 0, 0, err
	}
	page, start := PageLinesBefore(allLines, before, limit)
	return page, start, len(allLines), nil
}

func (m *Manager) readStreamFileAfter(id string, after int, clearOffset int64, p Provider) ([]string, error) {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return nil, err
	}

	path := filepath.Join(streamsDir, id+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return []string{}, nil
	}
	defer f.Close()

	// Seek past the clear offset so only post-clear content is read
	if clearOffset > 0 {
		if _, err := f.Seek(clearOffset, io.SeekStart); err != nil {
			return []string{}, nil
		}
	}

	var lines []string
	reader := NewStreamLineReader(f, id, "stream-file:after")
	lineIdx := 0
	for {
		b, _, err := reader.Next()
		if err != nil {
			break
		}
		// Skip transient lines so the `after` cursor counts the same filtered
		// history as the live path (HolderStreamProcess.lines).
		for _, nl := range normalizeFileLine(p, b) {
			if lineIdx >= after {
				lines = append(lines, string(nl))
			}
			lineIdx++
		}
	}
	return lines, nil
}

// normalizeFileLine applies the provider normalization (if p is non-nil) to a
// raw line from the stream file and drops nil and transient lines, mirroring
// HolderStreamProcess's handling of the same file.
func normalizeFileLine(p Provider, b []byte) [][]byte {
	var candidates [][]byte
	if p != nil {
		candidates = p.NormalizeStreamLine(b)
	} else {
		candidates = [][]byte{b}
	}
	out := candidates[:0]
	for _, nl := range candidates {
		if nl == nil || isTransientStreamLine(nl) {
			continue
		}
		out = append(out, nl)
	}
	return out
}

// GetController returns the controller session if it exists.
func (m *Manager) GetController() (*Session, error) {
	var s Session
	var status string
	var sessionType string
	var providerStr string
	var prompt, systemPrompt, currentTask, goal, goalsJSON, lastError sql.NullString
	err := m.db.QueryRow(
		`SELECT id, name, name_source, project_path, initial_prompt, system_prompt, status, type, provider, cli_session_id, model, current_task, goal, goals, last_error, clear_offset, created_at, updated_at
		 FROM sessions WHERE type = ? LIMIT 1`, string(TypeController),
	).Scan(&s.ID, &s.Name, &s.NameSource, &s.ProjectPath, &prompt, &systemPrompt, &status, &sessionType, &providerStr, &s.CliSessionID, &s.Model, &currentTask, &goal, &goalsJSON, &lastError, &s.ClearOffset, &s.CreatedAt, &s.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query controller session: %w", err)
	}
	s.Status = Status(status)
	s.Type = SessionType(sessionType)
	s.Provider = ProviderName(providerStr)
	if s.Provider == "" {
		s.Provider = ProviderClaude
	}
	if prompt.Valid {
		s.InitialPrompt = prompt.String
	}
	if systemPrompt.Valid {
		s.SystemPrompt = systemPrompt.String
	}
	if currentTask.Valid {
		s.CurrentTask = currentTask.String
	}
	if goal.Valid {
		s.Goal = goal.String
	}
	if goalsJSON.Valid {
		s.Goals = ParseGoalStack(goalsJSON.String)
	}
	if lastError.Valid {
		s.LastError = lastError.String
	}
	return &s, nil
}

// CreateController creates the singleton controller session.
// Returns the existing controller session if one already exists and is active.
func (m *Manager) CreateController(projectPath string) (*Session, error) {
	existing, err := m.GetController()
	if err != nil {
		return nil, err
	}
	if existing != nil && (existing.Status == StatusWorking || existing.Status == StatusIdle || existing.Status == StatusWaitingInput) {
		// Already running, return existing
		return existing, nil
	}

	// If a stopped controller exists, delete it first
	if existing != nil {
		_ = m.Delete(existing.ID)
	}

	provider := m.getProvider(ProviderClaude)

	id, err := newSessionID()
	if err != nil {
		return nil, fmt.Errorf("generate session id: %w", err)
	}
	name := "controller"

	mcpConfigPath, err := provider.SetupMCP(id, m.apiPort)
	if err != nil {
		return nil, fmt.Errorf("write mcp config: %w", err)
	}

	// Start stream process via holder
	sp, err := StartHolderStreamProcess(StreamOpts{
		SessionID:     id,
		ProjectPath:   projectPath,
		MCPConfigPath: mcpConfigPath,
		SystemPrompt:  m.systemPrompt,
		APIPort:       m.apiPort,
	}, provider)
	if err != nil {
		return nil, fmt.Errorf("start stream process for controller: %w", err)
	}
	m.wireSessionIDCallback(id, sp)
	sp.StartReadLoop()
	m.streamMu.Lock()
	m.streamProcesses[id] = sp
	m.streamMu.Unlock()

	now := time.Now()
	s := &Session{
		ID:          id,
		Name:        name,
		ProjectPath: projectPath,
		Status:      StatusIdle,
		Type:        TypeController,
		Provider:    ProviderClaude,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	_, err = m.db.Exec(
		`INSERT INTO sessions (id, name, project_path, initial_prompt, tmux_session, status, type, output_mode, provider, holder_pid, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.ProjectPath, s.InitialPrompt, "", string(s.Status), string(s.Type), "stream", string(s.Provider), sp.HolderPID(), s.CreatedAt, s.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert controller session: %w", err)
	}

	return s, nil
}

func (m *Manager) UpdateStatus(id string, status Status) error {
	now := time.Now()
	_, err := m.db.Exec("UPDATE sessions SET "+turnCompletedSet+", status = ?, updated_at = ? WHERE id = ?", turnCompletedArgs(status, now, string(status), now, id)...)
	if err == nil {
		m.fireStatusChange(id, status, "")
	}
	return err
}

// transitionStatus moves the session from `from` to `to` only when its current
// status is `from`, and reports whether it changed. Other statuses are left as
// they are.
func (m *Manager) transitionStatus(id string, from, to Status) (bool, error) {
	res, err := m.db.Exec("UPDATE sessions SET status = ?, updated_at = ? WHERE id = ? AND status = ?",
		string(to), time.Now(), id, string(from))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil
	}
	m.fireStatusChange(id, to, "")
	return true, nil
}

// markWorkingIfIdle sets the session to working only when it is idle, and
// reports whether it changed. Other statuses (waiting_input, paused, archived
// ...) are left as they are.
func (m *Manager) markWorkingIfIdle(id string) (bool, error) {
	return m.transitionStatus(id, StatusIdle, StatusWorking)
}

// MarkWorkingIfWaitingInput sets the session to working only when it is
// waiting_input, and reports whether it changed.
func (m *Manager) MarkWorkingIfWaitingInput(id string) (bool, error) {
	return m.transitionStatus(id, StatusWaitingInput, StatusWorking)
}

// UpdateStatusWithError updates the session status and records the last error message.
func (m *Manager) UpdateStatusWithError(id string, status Status, lastError string) error {
	now := time.Now()
	_, err := m.db.Exec("UPDATE sessions SET "+turnCompletedSet+", status = ?, last_error = ?, holder_pid = 0, updated_at = ? WHERE id = ?", turnCompletedArgs(status, now, string(status), lastError, now, id)...)
	if err == nil {
		m.fireStatusChange(id, status, lastError)
	}
	return err
}

// UpdateCliSessionID persists the CLI-assigned session ID to the database.
func (m *Manager) UpdateCliSessionID(id string, cliSessionID string) error {
	_, err := m.db.Exec("UPDATE sessions SET cli_session_id = ?, updated_at = ? WHERE id = ?", cliSessionID, time.Now(), id)
	return err
}

// MarkConversationStarted sets conversation_started = 1 for the session.
// This is called when the first successful turn completes so that subsequent
// auto-recoveries know they can safely use --resume.
func (m *Manager) MarkConversationStarted(id string) error {
	_, err := m.db.Exec("UPDATE sessions SET conversation_started = 1, updated_at = ? WHERE id = ?", time.Now(), id)
	return err
}

func (m *Manager) UpdateModel(id string, model string) error {
	_, err := m.db.Exec("UPDATE sessions SET model = ?, updated_at = ? WHERE id = ?", model, time.Now(), id)
	return err
}

// isTurnInProgress reports whether a turn is currently running for a session
// with the given status. waiting_input is a pause in the middle of a turn
// (permission prompt / escalation), so restarting the holder then would kill
// the turn just like during working.
func isTurnInProgress(status Status) bool {
	return status == StatusWorking || status == StatusWaitingInput
}

// SetPendingModel persists a model switch reservation. An empty model clears
// the reservation.
func (m *Manager) SetPendingModel(id string, model string) error {
	_, err := m.db.Exec("UPDATE sessions SET pending_model = ?, updated_at = ? WHERE id = ?", model, time.Now(), id)
	return err
}

// SwitchModel updates the session's model and applies it to any running CLI
// process. For resident providers (claude), the holder is restarted with
// --resume so the new model takes effect immediately while preserving the
// conversation history (or started fresh when no conversation exists yet).
// For one-shot providers (codex/cursor), the in-memory stream options are
// updated so the next turn re-spawns with the new model.
//
// While a turn is in progress the switch cannot be applied without killing
// the turn, so it is stored as a reservation (pending_model) instead and
// applied when the turn completes (applyPendingModel) or, at the latest, right
// before the next message is sent (SendKeysWithImages). Requesting the current
// model while a reservation exists cancels it; requesting another model
// overwrites it (#715).
func (m *Manager) SwitchModel(id string, model string) error {
	// spawnMu serializes this with the turn-complete apply path and
	// SendKeysWithImages so that a switch is applied either before the next
	// message is sent or not at all — never in the middle of a turn.
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()

	s, err := m.Get(id)
	if err != nil {
		return err
	}

	if isTurnInProgress(s.Status) {
		pending := model
		if model == s.Model {
			// Selecting the model that is already running cancels the reservation.
			pending = ""
		}
		if err := m.SetPendingModel(id, pending); err != nil {
			return fmt.Errorf("set pending model: %w", err)
		}
		m.logger.Info("model switch reserved until the current turn completes", "sessionId", id, "pendingModel", pending)
		return nil
	}

	if s.PendingModel != "" {
		if err := m.SetPendingModel(id, ""); err != nil {
			return fmt.Errorf("clear pending model: %w", err)
		}
		s.PendingModel = ""
	}
	return m.applyModelLocked(s, model)
}

// applyPendingModel applies a reserved model switch once the turn that was in
// progress has completed. It is a no-op when there is no reservation or when
// a new turn has already started (the reservation then waits for that turn).
func (m *Manager) applyPendingModel(id string) {
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()

	m.deletingMu.Lock()
	_, isDeleting := m.deletingSet[id]
	m.deletingMu.Unlock()
	if isDeleting {
		return
	}

	s, err := m.Get(id)
	if err != nil || s.PendingModel == "" || isTurnInProgress(s.Status) {
		return
	}
	if err := m.applyPendingModelLocked(s); err != nil {
		m.logger.Error("failed to apply pending model", "sessionId", id, "error", err)
	}
	// Re-broadcast the (unchanged) status so that clients refetch the session
	// and see the new model / cleared reservation.
	_ = m.UpdateStatus(id, s.Status)
}

// applyPendingModelLocked clears the reservation of s and switches to it.
// The caller must hold spawnMu and must have checked that no turn is running.
func (m *Manager) applyPendingModelLocked(s *Session) error {
	model := s.PendingModel
	if err := m.SetPendingModel(s.ID, ""); err != nil {
		return fmt.Errorf("clear pending model: %w", err)
	}
	s.PendingModel = ""
	m.logger.Info("applying reserved model switch", "sessionId", s.ID, "model", model)
	return m.applyModelLocked(s, model)
}

// applyModelLocked persists the new model and applies it to the session's
// running CLI process, if any. The caller must hold spawnMu.
func (m *Manager) applyModelLocked(s *Session, model string) error {
	id := s.ID
	if err := m.UpdateModel(id, model); err != nil {
		return fmt.Errorf("update model: %w", err)
	}
	s.Model = model

	m.streamMu.Lock()
	sp, hasProcess := m.streamProcesses[id]
	m.streamMu.Unlock()

	if m.getProvider(s.Provider).IsOneShot() {
		// One-shot providers re-spawn the CLI on every turn. Spawning a
		// prompt-less resume process here would exit immediately (#643), so
		// only update the in-memory stream options that restartForCodex
		// reuses for the next turn. Without a stream process the next spawn
		// reads the model from the DB.
		if hasProcess {
			sp.SetModel(model)
		}
		return nil
	}

	// Resident provider (claude): restart the holder with the new model only
	// if one is active. Without an active holder, the next spawn (reconnect /
	// auto-recovery) picks up the new model from the DB.
	if !hasProcess && !IsHolderAlive(s.HolderPID) {
		return nil
	}

	if !s.ConversationStarted {
		// The holder was already spawned (Create / Duplicate) with the old
		// model but no turn has completed, so there is no conversation to
		// resume. Start a fresh CLI with the new model; otherwise the old
		// process keeps running and its init event even overwrites the DB
		// model back to the old one (#714).
		m.logger.Info("switching model via fresh holder start (conversation not started)", "sessionId", id, "model", model)
		var base *StreamOpts
		if hasProcess {
			sp.mu.RLock()
			o := sp.streamOpts
			sp.mu.RUnlock()
			base = &o
		}
		return m.respawnHolderLocked(s, false, "", base)
	}

	cliSessionID := s.CliSessionID
	if cliSessionID == "" {
		cliSessionID = ReadCLISessionID(id, m.getProvider(s.Provider), s.ClearOffset)
	}
	if cliSessionID == "" {
		return fmt.Errorf("session %s has no CLI session ID; cannot resume conversation", id)
	}
	m.logger.Info("switching model via holder restart", "sessionId", id, "model", model)
	return m.respawnHolderLocked(s, true, cliSessionID, nil)
}

func (m *Manager) UpdateContext(id string, currentTask, goal string) error {
	_, err := m.db.Exec("UPDATE sessions SET current_task = ?, goal = ?, updated_at = ? WHERE id = ?", currentTask, goal, time.Now(), id)
	return err
}

func (m *Manager) CreateGoal(id string, currentTask, goal string, subgoal bool) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}

	entry := GoalEntry{CurrentTask: currentTask, Goal: goal, StartedAt: time.Now()}
	var newGoals GoalStack
	if subgoal {
		newGoals = s.Goals.Push(entry)
	} else {
		newGoals = GoalStack{entry}
	}

	_, err = m.db.Exec(
		"UPDATE sessions SET current_task = ?, goal = ?, goals = ?, updated_at = ? WHERE id = ?",
		currentTask, goal, newGoals.ToJSON(), time.Now(), id,
	)
	return err
}

// CompleteGoalResult contains the result of completing a goal.
type CompleteGoalResult struct {
	CompletedGoal   *GoalEntry // the goal that was just completed
	ParentGoal      *GoalEntry // the new top of stack (nil if empty)
	AutoArchived    bool       // true if session was auto-archived (ephemeral with empty goal stack)
	ParentSessionID string     // parent session ID for notification (set when auto-archived)
	SessionName     string     // name of the completed session
}

func (m *Manager) CompleteGoal(id string, report string) (*CompleteGoalResult, error) {
	s, err := m.Get(id)
	if err != nil {
		return nil, err
	}

	completedGoal := s.Goals.Top()
	newGoals := s.Goals.Pop()

	var currentTask, goal string
	if top := newGoals.Top(); top != nil {
		currentTask = top.CurrentTask
		goal = top.Goal
	}

	tx, err := m.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	_, err = tx.Exec(
		"UPDATE sessions SET current_task = ?, goal = ?, goals = ?, updated_at = ? WHERE id = ?",
		currentTask, goal, newGoals.ToJSON(), time.Now(), id,
	)
	if err != nil {
		return nil, err
	}

	result := &CompleteGoalResult{}
	if completedGoal != nil {
		copied := *completedGoal
		result.CompletedGoal = &copied
	}
	if top := newGoals.Top(); top != nil {
		result.ParentGoal = top
	}

	// When goal stack is empty and session is ephemeral, auto-archive and save report
	if newGoals.Top() == nil && s.Type == TypeEphemeral {
		if report != "" {
			_, err = tx.Exec(
				"UPDATE sessions SET completion_report = ?, status = ?, updated_at = ? WHERE id = ?",
				report, string(StatusArchived), time.Now(), id,
			)
		} else {
			_, err = tx.Exec(
				"UPDATE sessions SET status = ?, updated_at = ? WHERE id = ?",
				string(StatusArchived), time.Now(), id,
			)
		}
		if err != nil {
			return nil, err
		}
		result.AutoArchived = true
		result.ParentSessionID = s.ParentSessionID
		result.SessionName = s.Name
	} else if report != "" {
		// Save completion report even if not auto-archiving
		_, err = tx.Exec(
			"UPDATE sessions SET completion_report = ?, updated_at = ? WHERE id = ?",
			report, time.Now(), id,
		)
		if err != nil {
			return nil, err
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}

	return result, nil
}

// ListRecentProjects returns recently used project paths, ordered by last usage.
func (m *Manager) ListRecentProjects(limit int) ([]RecentProject, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := m.db.Query(
		`SELECT project_path, MAX(updated_at) AS last_used_at, COUNT(*) AS session_count
		 FROM sessions
		 WHERE type != 'controller'
		   AND project_path NOT LIKE '%/.agmux/workspaces/%'
		 GROUP BY project_path
		 ORDER BY last_used_at DESC
		 LIMIT ?`, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query recent projects: %w", err)
	}
	defer rows.Close()

	var projects []RecentProject
	for rows.Next() {
		var p RecentProject
		var lastUsed string
		if err := rows.Scan(&p.ProjectPath, &lastUsed, &p.SessionCount); err != nil {
			return nil, fmt.Errorf("scan recent project: %w", err)
		}
		p.LastUsedAt, _ = time.Parse(time.RFC3339, lastUsed)
		projects = append(projects, p)
	}
	return projects, rows.Err()
}

// Reconnect restarts the CLI process for an existing session,
// preserving the CLI session ID (--resume) and injecting a fresh MCP config.
func (m *Manager) Reconnect(id string) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	m.disarmAutoStop(id)

	provider := m.getProvider(s.Provider)

	// Resume the existing CLI session to preserve conversation history.
	// Prefer DB-stored cli_session_id; fall back to JSONL file scan.
	cliSessionID := s.CliSessionID
	if cliSessionID == "" {
		cliSessionID = ReadCLISessionID(id, provider, s.ClearOffset)
	}

	// Only resume if a conversation turn has been completed before.
	// If conversation_started is false, resuming a non-existent conversation
	// causes "No conversation found with session ID" errors.
	canResume := s.ConversationStarted

	// If the CLI transcript is gone, --resume exits 1 with "No conversation
	// found". Check before stopping the existing process, which may hold the
	// only copy of the conversation in memory.
	if err := checkResumableTranscript(provider, s.ProjectPath, cliSessionID, canResume); err != nil {
		return fmt.Errorf("session %s: refusing to reconnect: %w", id, err)
	}

	// Stop existing stream process if any
	m.stopStreamProcess(id)

	// Generate fresh MCP config
	mcpConfigPath, err := provider.SetupMCP(id, m.apiPort)
	if err != nil {
		return fmt.Errorf("write mcp config: %w", err)
	}

	m.killStaleHolder(id)
	sp, err := m.startHolder(StreamOpts{
		SessionID:     id,
		ProjectPath:   s.ProjectPath,
		MCPConfigPath: mcpConfigPath,
		SystemPrompt:  m.buildEffectiveSystemPrompt(s.SystemPrompt),
		Resume:        canResume,
		CLISessionID:  cliSessionID,
		Model:         s.Model,
		APIPort:       m.apiPort,
		ClearOffset:   s.ClearOffset,
	}, provider)
	if err != nil {
		return fmt.Errorf("start stream process: %w", err)
	}
	m.wireSessionIDCallback(id, sp)
	sp.StartReadLoop()
	m.streamMu.Lock()
	m.streamProcesses[id] = sp
	m.streamMu.Unlock()
	m.updateHolderPID(id, sp.HolderPID())

	_, err = m.db.Exec("UPDATE sessions SET status = ?, last_error = NULL, updated_at = ? WHERE id = ?", string(StatusWorking), time.Now(), id)
	return err
}

// Restart stops the existing holder/claude processes and spawns a new one with
// --resume, preserving the conversation history (CLI session ID). Unlike Reconnect,
// Restart explicitly requires conversation_started to be true and returns an error
// if there is no CLI session ID to resume.
func (m *Manager) Restart(id string) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	m.disarmAutoStop(id)

	if !s.ConversationStarted {
		return fmt.Errorf("session %s has not started a conversation; use start instead of restart", id)
	}

	cliSessionID := s.CliSessionID
	if cliSessionID == "" {
		cliSessionID = ReadCLISessionID(id, m.getProvider(s.Provider), s.ClearOffset)
	}
	if cliSessionID == "" {
		return fmt.Errorf("session %s has no CLI session ID; cannot resume conversation", id)
	}

	// The Claude CLI may delete old transcripts. If the file is gone, a
	// long-running process holds the only copy of the conversation in memory,
	// so abort before stopping it.
	if m.getProvider(s.Provider).Name() == ProviderClaude {
		if err := checkClaudeTranscriptExists(s.ProjectPath, cliSessionID); err != nil {
			return fmt.Errorf("session %s: refusing to restart: %w", id, err)
		}
	}

	// Hold spawnMu across the kill -> spawn -> DB update sequence so that the
	// SendKeysWithImages auto-recovery path (which also takes spawnMu before
	// spawning) cannot spawn a second holder for the same session while we are
	// waiting for the old holder to exit. Without this, the DB holder_pid gets
	// overwritten and the losing holder leaks as an orphan (#681).
	//
	// Lock order: spawnMu is the outermost lock; streamMu is only taken inside
	// via helpers (stopStreamProcess etc.), matching SendKeysWithImages.
	m.spawnMu.Lock()
	defer m.spawnMu.Unlock()

	// Reset status to idle before spawning new holder
	if _, err := m.db.Exec("UPDATE sessions SET status = ?, last_error = NULL, updated_at = ? WHERE id = ?", string(StatusIdle), time.Now(), id); err != nil {
		return fmt.Errorf("reset session status: %w", err)
	}

	// No prompt is sent on restart, so the CLI waits for input and no result
	// will ever arrive: the session stays idle (set above), not working.
	return m.respawnHolderLocked(s, true, cliSessionID, nil)
}

// respawnHolderLocked stops the session's current holder/CLI and spawns a new
// one with the session's current settings (model etc.). When resume is true
// the CLI resumes cliSessionID; otherwise a fresh CLI session is started and
// the stored cli_session_id is reset so the UUID of the discarded process is
// never reused (#704). base, when non-nil, is the in-memory StreamOpts of the
// process being replaced and carries over options that are not persisted in
// the DB (e.g. Worktree, FullAuto).
//
// The session status is left untouched. The caller must hold spawnMu (#681).
func (m *Manager) respawnHolderLocked(s *Session, resume bool, cliSessionID string, base *StreamOpts) error {
	id := s.ID
	provider := m.getProvider(s.Provider)

	// Stop existing stream process
	m.stopStreamProcess(id)

	// Generate fresh MCP config
	mcpConfigPath, err := provider.SetupMCP(id, m.apiPort)
	if err != nil {
		return fmt.Errorf("write mcp config: %w", err)
	}

	// Kill any stale holder process
	m.killStaleHolder(id)

	if !resume {
		cliSessionID = ""
		if err := m.UpdateCliSessionID(id, ""); err != nil {
			return fmt.Errorf("reset cli session id: %w", err)
		}
	}

	var opts StreamOpts
	if base != nil {
		opts = *base
	}
	opts.SessionID = id
	opts.ProjectPath = s.ProjectPath
	opts.MCPConfigPath = mcpConfigPath
	opts.SystemPrompt = m.buildEffectiveSystemPrompt(s.SystemPrompt)
	opts.Resume = resume
	opts.CLISessionID = cliSessionID
	opts.Model = s.Model
	opts.APIPort = m.apiPort
	opts.ClearOffset = s.ClearOffset
	opts.InitialPrompt = ""

	sp, err := m.startHolder(opts, provider)
	if err != nil {
		return fmt.Errorf("start stream process: %w", err)
	}
	m.wireSessionIDCallback(id, sp)
	sp.StartReadLoop()
	m.streamMu.Lock()
	m.streamProcesses[id] = sp
	m.streamMu.Unlock()
	m.updateHolderPID(id, sp.HolderPID())
	return nil
}

// startHolder spawns a holder stream process. Tests can override it via
// startHolderFn to avoid launching real holder/CLI processes.
func (m *Manager) startHolder(opts StreamOpts, provider Provider) (*HolderStreamProcess, error) {
	if m.startHolderFn != nil {
		return m.startHolderFn(opts, provider)
	}
	return StartHolderStreamProcess(opts, provider)
}

// waitForProcessExit polls until the given PID no longer exists or the timeout expires.
// This is needed because os.Process.Wait() only works for child processes on Unix,
// not for processes found via os.FindProcess() after a server restart.
func waitForProcessExit(pid int, timeout, interval time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !IsHolderAlive(pid) {
			return
		}
		time.Sleep(interval)
	}
}

// DismissTask writes a dismissed task_notification event to the JSONL stream
// for frontend record-keeping, and directly decrements the running task count
// in the stream process. The readLoop reads from the holder socket (claude stdout),
// not the JSONL file, so there is no double-decrement risk.
func (m *Manager) DismissTask(sessionID, taskID string) error {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return fmt.Errorf("get streams dir: %w", err)
	}

	type dismissEvent struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		TaskID  string `json:"task_id"`
		Status  string `json:"status"`
	}
	ev := dismissEvent{
		Type:    "system",
		Subtype: "task_notification",
		TaskID:  taskID,
		Status:  "dismissed",
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal dismiss event: %w", err)
	}

	path := filepath.Join(streamsDir, sessionID+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open stream file: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteString(string(line) + "\n"); err != nil {
		return fmt.Errorf("write dismiss event: %w", err)
	}

	// Decrement running tasks in stream process if present
	m.streamMu.Lock()
	sp, ok := m.streamProcesses[sessionID]
	m.streamMu.Unlock()
	if ok {
		sp.DecrementRunningTasks()
	}

	// Remove DB row so the background task list endpoint stops returning it.
	if m.backgroundTasks != nil {
		if err := m.backgroundTasks.Dismiss(sessionID, taskID); err != nil {
			m.logger.Warn("failed to dismiss background task in DB", "sessionId", sessionID, "taskId", taskID, "error", err)
		}
	}

	return nil
}

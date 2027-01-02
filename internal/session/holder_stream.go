package session

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/myuon/agmux/internal/db"
)

// ImageData represents a base64-encoded image to be sent with a message.
type ImageData struct {
	Data      string `json:"data"`
	MediaType string `json:"mediaType"`
}

// streamEvent is a minimal struct for parsing event type and subtype from JSONL lines.
type streamEvent struct {
	Type    string          `json:"type"`
	Subtype string          `json:"subtype"`
	TaskID  string          `json:"task_id"`
	Patch   json.RawMessage `json:"patch"`
}

// typeOnlyEvents are the event types for which callers of parseStreamEvent
// and isTransientStreamLine need nothing but the type.
var typeOnlyEvents = []string{"stream_event", "user", "assistant", "tool_progress"}

// leadingTypeOnlyEvent returns the type of a line that starts with
// {"type":"<one of typeOnlyEvents>", or "" for any other line. These lines are
// the bulk of a stream file, and decoding each of them took most of the time
// needed to load the files at daemon startup. The rest of the line is not
// validated.
func leadingTypeOnlyEvent(line []byte) string {
	rest, ok := bytes.CutPrefix(line, []byte(`{"type":"`))
	if !ok {
		return ""
	}
	for _, typ := range typeOnlyEvents {
		if len(rest) > len(typ) && rest[len(typ)] == '"' && string(rest[:len(typ)]) == typ {
			return typ
		}
	}
	return ""
}

// parseStreamEvent parses the type and subtype from a JSONL line. For
// typeOnlyEvents only Type may be set.
// Returns zero value if the line is not valid JSON, except that a line
// recognized by leadingTypeOnlyEvent is not validated.
func parseStreamEvent(line []byte) streamEvent {
	if len(line) == 0 || line[0] != '{' {
		return streamEvent{}
	}
	if typ := leadingTypeOnlyEvent(line); typ != "" {
		return streamEvent{Type: typ}
	}
	var ev streamEvent
	if json.Unmarshal(line, &ev) != nil {
		return streamEvent{}
	}
	return ev
}

// ReadCLISessionID reads the CLI-assigned session ID from a stream JSONL file.
// It delegates parsing to the given provider.
// clearOffset is the byte offset recorded by the most recent Clear() call;
// lines before this offset belong to a cleared (and possibly already-consumed)
// conversation and must be ignored, otherwise a stale CLI session ID can be
// resurrected after Clear() and passed back to the CLI as if it were still valid.
// Returns empty string if no successful session was found after clearOffset.
func ReadCLISessionID(agmuxSessionID string, provider Provider, clearOffset int64) string {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return ""
	}
	path := filepath.Join(streamsDir, agmuxSessionID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	// Seek past the clear offset so only post-clear content is scanned.
	if clearOffset > 0 {
		if _, err := f.Seek(clearOffset, io.SeekStart); err != nil {
			return ""
		}
	}

	var lastSessionID string
	reader := NewStreamLineReader(f, agmuxSessionID, "stream-file:cli-session-id")
	for {
		b, oversized, err := reader.Next()
		if err != nil {
			break
		}
		if oversized {
			continue // skipped (warned by the reader)
		}
		if sid, ok := provider.ParseSessionID(b); ok {
			lastSessionID = sid
		}
	}
	return lastSessionID
}

// ReadModelFromStream reads the model name from a stream JSONL file.
// It delegates parsing to the given provider.
// Returns empty string if no model was found.
func ReadModelFromStream(agmuxSessionID string, provider Provider) string {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		slog.Default().Debug("ReadModelFromStream: failed to get streams dir", "sessionId", agmuxSessionID, "error", err)
		return ""
	}
	path := filepath.Join(streamsDir, agmuxSessionID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		slog.Default().Debug("ReadModelFromStream: failed to open stream file", "sessionId", agmuxSessionID, "path", path, "error", err)
		return ""
	}
	defer f.Close()

	reader := NewStreamLineReader(f, agmuxSessionID, "stream-file:model")
	for {
		b, oversized, err := reader.Next()
		if err != nil {
			if err != io.EOF {
				slog.Default().Debug("ReadModelFromStream: reader error", "sessionId", agmuxSessionID, "error", err)
			}
			break
		}
		if oversized {
			continue // skipped (warned by the reader)
		}
		if model, ok := provider.ParseModel(b); ok {
			return model
		}
	}
	return ""
}

// HolderStreamProcess manages a CLI process through a holder subprocess.
// Instead of directly holding pipes to the CLI process, it communicates
// through a Unix socket to the holder.
type HolderStreamProcess struct {
	conn      net.Conn
	lines     []string
	mu        sync.RWMutex
	done      chan struct{} // closed when the holder's CLI process has exited
	sessionID string       // CLI session ID
	provider  Provider
	holderPID int

	// Fields for Codex followup support
	streamOpts StreamOpts

	// stopped is true when Stop() was called explicitly
	stopped bool

	// disconnected is true when Disconnect() was called: the daemon closed
	// its socket on purpose (server shutdown) while the holder stays alive.
	// Unlike stopped it is never reset, so a concurrent Codex restart cannot
	// re-enable the exit callback. See #717.
	disconnected bool

	// holderError stores the last error reported by the holder via "error" control message
	holderError string

	// modelCaptured is true once the model has been captured
	modelCaptured bool

	// contextTokens and contextWindow track context usage parsed from
	// assistant/result stream events.
	contextTokens int64
	contextWindow int64
	// lastContextTokens is the context size of the latest Claude assistant
	// message (message.usage input + cache_read + cache_creation), or the
	// post_tokens of a later compact_boundary. Used by idle compaction.
	lastContextTokens int64

	// Periodic notification fields
	notifyInterval time.Duration              // notification interval for background tasks
	notifyCancel   context.CancelFunc         // stops the periodic notification goroutine
	sendKeysFunc   func(sessionID string, text string) error // injected send function

	// Callbacks
	onSessionID      func(cliSessionID string)
	onModel          func(model string)
	onNewLines       func(sessionID string, newLines []string, total int)
	onProcessExit    func(sessionID string, exitErr error)
	onTurnComplete   func(sessionID string)
	onTurnStart      func(sessionID string) // system/init: the CLI began a turn (possibly on its own)
	onTurnFailed     func(sessionID string) // result event with a non-success subtype
	onHolderRestart  func(sessionID string, newPID int)
	onContextUsage   func(sessionID string, contextTokens, contextWindow int64)
	runningTasks     int

	// replayedTurnEnd is the turn end found at the tail of the stream file
	// when it was loaded (see loadExistingLines / ReplayedTurnEnd), and
	// replayedTurnEndLine is the raw line of that event.
	replayedTurnEnd     TurnEnd
	replayedTurnEndLine string
	// handledTurnEndLine is set by MarkReplayedTurnEndHandled. The holder
	// writes a line to the file before it broadcasts it, so a line written
	// just after the daemon connected can be both loaded from the file and
	// read from the socket; readLoop skips the turn callbacks for that one
	// line so a turn end the caller already applied is not handled twice.
	handledTurnEndLine string

	// recoveredAt is when RecoverStreamProcesses reconnected to this holder
	// after a daemon restart (zero for any other process). Set before
	// StartReadLoop and never changed afterwards.
	recoveredAt time.Time
}

// errHolderConnEOF reports that the holder closed the socket without sending
// an "exited" event first.
var errHolderConnEOF = errors.New("holder conn closed (EOF, holder presumed exited)")

// cliExitError reports that the CLI exited with a non-zero code.
type cliExitError struct {
	code int
	msg  string
}

func (e *cliExitError) Error() string {
	if e.msg == "" {
		return fmt.Sprintf("exit code %d", e.code)
	}
	return fmt.Sprintf("exit code %d: %s", e.code, e.msg)
}

// TurnEnd describes how the last turn recorded in a stream file ended.
type TurnEnd int

const (
	// TurnEndNone: the stream does not end with a finished turn (a turn is in
	// progress, or nothing was recorded).
	TurnEndNone TurnEnd = iota
	// TurnEndComplete: the last turn ended with a successful result
	// (Claude "result"/"success", Codex "turn.completed").
	TurnEndComplete
	// TurnEndFailed: the last turn ended with a non-success result.
	TurnEndFailed
)

// turnEndTracker follows turn boundaries over raw stream lines, mirroring
// the rules readLoop uses to fire onTurnComplete / onTurnFailed: a result
// only ends the turn when no background task is running, and any later user
// or assistant event means a new turn has started.
//
// Unlike readLoop, which counts tasks from the moment it connected, the
// tracker sees the whole file, where some tasks never report an end (the CLI
// was restarted while they ran) and task IDs can be reused. To keep such
// leftovers from blocking every later turn, only tasks started since the
// previous result are considered, tracked per start.
type turnEndTracker struct {
	openTasks map[string]int // task_id -> starts not yet ended, since the last result
	end       TurnEnd
	endLine   string
}

func (t *turnEndTracker) apply(line []byte) {
	ev := parseStreamEvent(line)
	switch ev.Type {
	case "system":
		switch ev.Subtype {
		case "task_started":
			if t.openTasks == nil {
				t.openTasks = make(map[string]int)
			}
			t.openTasks[ev.TaskID]++
		case "task_notification":
			t.taskDone(ev.TaskID)
		case "task_updated":
			var patch struct {
				Status string `json:"status"`
			}
			if len(ev.Patch) > 0 && json.Unmarshal(ev.Patch, &patch) == nil {
				switch patch.Status {
				case "completed", "failed", "killed":
					t.taskDone(ev.TaskID)
				}
			}
		}
	case "result":
		if len(t.openTasks) == 0 {
			if ev.Subtype == "success" {
				t.end = TurnEndComplete
			} else {
				t.end = TurnEndFailed
			}
			t.endLine = string(line)
		}
		t.openTasks = nil
	case "turn.completed":
		t.end = TurnEndComplete
		t.endLine = string(line)
	case "user", "assistant", "turn.started":
		t.end = TurnEndNone
		t.endLine = ""
	}
}

func (t *turnEndTracker) taskDone(taskID string) {
	n, ok := t.openTasks[taskID]
	if !ok {
		return
	}
	if n <= 1 {
		delete(t.openTasks, taskID)
	} else {
		t.openTasks[taskID] = n - 1
	}
}

// ReplayedTurnEnd reports how the last turn in the stream file ended, as
// seen when the file was loaded at start/reconnect. A holder keeps running
// (and writing the stream file) while the daemon is down, so a turn can end
// with nobody connected to receive the result event; the caller uses this to
// apply the turn end it missed (#855).
func (sp *HolderStreamProcess) ReplayedTurnEnd() TurnEnd {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return sp.replayedTurnEnd
}

// MarkReplayedTurnEndHandled records that the caller applied the turn end
// reported by ReplayedTurnEnd, so the same event arriving again over the
// socket does not fire onTurnComplete / onTurnFailed a second time. Call it
// before StartReadLoop.
func (sp *HolderStreamProcess) MarkReplayedTurnEndHandled() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.handledTurnEndLine = sp.replayedTurnEndLine
}

// consumeHandledTurnEndLine reports whether line is the turn-end line the
// caller already applied, and forgets it so only the first copy received
// from the socket is treated as a duplicate.
func (sp *HolderStreamProcess) consumeHandledTurnEndLine(line string) bool {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if sp.handledTurnEndLine == "" || sp.handledTurnEndLine != line {
		return false
	}
	sp.handledTurnEndLine = ""
	return true
}

// contextTokensFromLine extracts the context size from a Claude stream line:
// for an assistant message, input + cache_read + cache_creation of
// message.usage of a main-thread message; for a compact_boundary,
// compact_metadata.post_tokens. ok is false for any other line.
func contextTokensFromLine(line []byte) (int64, bool) {
	isAssistant := bytes.Contains(line, []byte(`"type":"assistant"`))
	isBoundary := bytes.Contains(line, []byte(`"compact_boundary"`))
	if !isAssistant && !isBoundary {
		return 0, false
	}
	var ev struct {
		Type            string `json:"type"`
		Subtype         string `json:"subtype"`
		ParentToolUseID string `json:"parent_tool_use_id"`
		Message         struct {
			Usage *usageInfo `json:"usage"`
		} `json:"message"`
		CompactMetadata *struct {
			PostTokens int64 `json:"post_tokens"`
		} `json:"compact_metadata"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return 0, false
	}
	switch {
	case ev.Type == "assistant" && ev.Message.Usage != nil && ev.ParentToolUseID == "":
		// Subagent messages (parent_tool_use_id set) report the subagent's
		// own context, not the session's.
		u := ev.Message.Usage
		n := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
		if n <= 0 {
			return 0, false
		}
		return n, true
	case ev.Type == "system" && ev.Subtype == "compact_boundary" && ev.CompactMetadata != nil && ev.CompactMetadata.PostTokens > 0:
		return ev.CompactMetadata.PostTokens, true
	}
	return 0, false
}

// assistantContextTokens returns the context size from an assistant line's
// message.usage (main thread only).
func assistantContextTokens(line []byte) (int64, bool) {
	if !bytes.Contains(line, []byte(`"type":"assistant"`)) {
		return 0, false
	}
	return contextTokensFromLine(line)
}

// usageInfo is a minimal struct for parsing token usage from an assistant
// message's "usage" field.
type usageInfo struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
}

// assistantUsage is a minimal struct for parsing usage data from an
// assistant stream event.
type assistantUsage struct {
	Type  string    `json:"type"`
	Usage usageInfo `json:"usage"`
}

// modelUsageEntry is a minimal struct for parsing per-model usage data from
// a result stream event.
type modelUsageEntry struct {
	ContextWindow int64 `json:"contextWindow"`
}

// resultModelUsage is a minimal struct for parsing the modelUsage field from
// a result stream event.
type resultModelUsage struct {
	Type       string                     `json:"type"`
	ModelUsage map[string]modelUsageEntry `json:"modelUsage"`
}

// credentialRepairer is implemented by providers whose CLI can be wedged by
// broken credential storage that agmux is able to repair before spawning.
type credentialRepairer interface {
	RepairCredentials() (ClaudeCredentialState, error)
}

// repairProviderCredentials gives the provider a chance to clear out
// credential state that would make the CLI fail to authenticate. Failures are
// logged and swallowed: a spawn that might work is better than one refused
// over a diagnostic that could not run.
func repairProviderCredentials(sessionID string, provider Provider) {
	r, ok := provider.(credentialRepairer)
	if !ok {
		return
	}
	state, err := r.RepairCredentials()
	if err != nil {
		slog.Warn("credential repair failed", "component", "session_manager", "sessionId", sessionID, "provider", provider.Name(), "error", err)
		return
	}
	switch state {
	case ClaudeCredsRepaired:
		slog.Info("removed expired keychain credentials; CLI will use ~/.claude/.credentials.json", "component", "session_manager", "sessionId", sessionID, "provider", provider.Name())
	case ClaudeCredsUnrecoverable:
		slog.Warn("keychain credentials are expired and ~/.claude/.credentials.json cannot replace them; run `claude` and re-login", "component", "session_manager", "sessionId", sessionID, "provider", provider.Name())
	}
}

// StartHolderStreamProcess starts a CLI process via a holder subprocess.
func StartHolderStreamProcess(opts StreamOpts, provider Provider) (*HolderStreamProcess, error) {
	repairProviderCredentials(opts.SessionID, provider)

	// Build the command that the holder will execute
	cmd := provider.BuildStreamCommand(opts)
	cmd.Env = provider.AppendOTelEnv(cmd.Env, 0)

	cmdArgs := append([]string{cmd.Path}, cmd.Args[1:]...)

	// Spawn the holder process
	pid, err := SpawnHolder(opts.SessionID, cmdArgs, opts.ProjectPath, cmd.Env, provider.IsOneShot())
	if err != nil {
		return nil, fmt.Errorf("spawn holder: %w", err)
	}

	// Connect to the holder's socket, verifying via hello handshake that we
	// connected to the holder we just spawned (not a previous holder still
	// shutting down on the same socket path). See #656.
	conn, err := ConnectToHolderExpectingPID(opts.SessionID, pid)
	if err != nil {
		// Kill the orphaned holder so it does not silently process the
		// prompt with no daemon listening, leaving the session stuck.
		if p, ferr := os.FindProcess(pid); ferr == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
		return nil, fmt.Errorf("connect to holder: %w", err)
	}

	sp := &HolderStreamProcess{
		conn:       conn,
		done:       make(chan struct{}),
		sessionID:  opts.CLISessionID,
		provider:   provider,
		holderPID:  pid,
		streamOpts: opts,
	}

	// Load existing lines from JSONL file (respecting clear offset)
	sp.loadExistingLines(opts.SessionID, opts.ClearOffset)

	// NOTE: readLoop is NOT started here. The caller must call sp.StartReadLoop()
	// after wiring all callbacks (e.g. wireSessionIDCallback) to avoid a race
	// window where events arrive before onNewLines is set.

	return sp, nil
}

// StartReadLoop starts the background goroutine that reads lines from the
// holder socket and dispatches them via onNewLines. It must be called after
// all callbacks (onNewLines, onSessionID, etc.) have been wired, so that no
// event is dropped between process start and callback registration.
func (sp *HolderStreamProcess) StartReadLoop() {
	go sp.readLoop()
}

// ReconnectHolderStreamProcess reconnects to an existing holder process.
func ReconnectHolderStreamProcess(opts StreamOpts, provider Provider, holderPID int) (*HolderStreamProcess, error) {
	if !IsHolderAlive(holderPID) {
		return nil, fmt.Errorf("holder process %d is not alive", holderPID)
	}

	// Verify hello handshake matches the expected holder PID. This prevents
	// the daemon from binding to a stale socket bound by a previous holder
	// that happens to share the path (see #656).
	conn, err := ConnectToHolderExpectingPID(opts.SessionID, holderPID)
	if err != nil {
		// On daemon restart we may be reconnecting to a holder that was
		// spawned by an older agmux binary which doesn't speak the hello
		// protocol. In that case ConnectToHolderExpectingPID with a non-zero
		// PID fails (by design, see Follow-up 1 of PR #657 review). If the
		// holder PID is still alive, fall back to a non-PID-verifying
		// connect — there is no race partner during recover so PID
		// verification offers no additional safety here.
		if IsHolderAlive(holderPID) {
			slog.Warn("holder: PID-verified reconnect failed, retrying without PID verification (may be pre-hello binary)",
				"sessionId", opts.SessionID, "holderPid", holderPID, "error", err)
			var fallbackErr error
			conn, fallbackErr = ConnectToHolderExpectingPID(opts.SessionID, 0)
			if fallbackErr != nil {
				return nil, fmt.Errorf("reconnect to holder (fallback): %w", fallbackErr)
			}
		} else {
			return nil, fmt.Errorf("reconnect to holder: %w", err)
		}
	}

	sp := &HolderStreamProcess{
		conn:       conn,
		done:       make(chan struct{}),
		sessionID:  opts.CLISessionID,
		provider:   provider,
		holderPID:  holderPID,
		streamOpts: opts,
	}

	// Load all existing lines from JSONL file (respecting clear offset)
	sp.loadExistingLines(opts.SessionID, opts.ClearOffset)

	// NOTE: readLoop is NOT started here. The caller must call sp.StartReadLoop()
	// after wiring all callbacks (e.g. wireSessionIDCallback) to avoid a race
	// window where events arrive before onNewLines is set.

	return sp, nil
}

func (sp *HolderStreamProcess) loadExistingLines(sessionID string, clearOffset int64) {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return
	}
	path := filepath.Join(streamsDir, sessionID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	// Seek past the clear offset so only post-clear content is loaded
	if clearOffset > 0 {
		if _, err := f.Seek(clearOffset, io.SeekStart); err != nil {
			return
		}
	}

	// An oversized line (e.g. from a session recorded before the holder
	// replaced them) is turned into the same replacement line the holder
	// writes, so the line count matches the live path.
	reader := NewStreamLineReader(f, sp.streamOpts.SessionID, "stream-file:load")
	var turns turnEndTracker
	for {
		line, _, err := reader.Next()
		if err != nil {
			break
		}
		turns.apply(line)
		// Normalize lines from JSONL (holder writes raw lines)
		normalizedLines := sp.provider.NormalizeStreamLine(line)
		for _, normalized := range normalizedLines {
			if normalized == nil {
				continue
			}
			normalizedStr := string(normalized)

			// Skip transient lines (stream_event, thinking_tokens): not for history
			if isTransientStreamLine(normalized) {
				continue
			}

			sp.lines = append(sp.lines, normalizedStr)
			if n, ok := contextTokensFromLine(normalized); ok {
				sp.lastContextTokens = n
			}
		}
	}

	sp.replayedTurnEnd = turns.end
	sp.replayedTurnEndLine = turns.endLine

	// Drop any per-session normalization state left over from replay (e.g.
	// cursor thinking deltas whose `completed` never arrived because the
	// underlying CLI process died mid-turn). Without this, live events
	// arriving after a reconnect could be prefixed with stale thinking text
	// from a previous turn.
	//
	// We pass the empty string to clear every buffer this provider instance
	// is currently holding: providers are created per-stream by Manager (see
	// Manager.getProvider), and the cursor provider's buffers are keyed by
	// the cursor CLI session_id (read from JSONL events) — not the agmux
	// session ID we'd otherwise pass here — so a targeted delete would miss
	// the buffer when the agmux/CLI IDs differ.
	sp.provider.ResetBuffers("")
}

func (sp *HolderStreamProcess) readLoop() {
	defer close(sp.done)

	// completedTaskIDs tracks task IDs that have already been decremented from
	// runningTasks, preventing double-decrement when both task_notification and
	// task_updated fire for the same task.
	completedTaskIDs := make(map[string]struct{})

	reader := bufio.NewReader(sp.conn)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				// The daemon closed the socket itself (Disconnect on server
				// shutdown, or Stop). This is the expected way the loop ends,
				// not a failure.
				slog.Debug("holder stream: connection closed", "error", err)
			} else if err != io.EOF {
				slog.Error("holder stream: read error", "error", err)
			}
			// EOF / read error on the holder socket after a successful PID
			// handshake means the holder went away unexpectedly. Without
			// firing onProcessExit here the daemon would never receive an
			// "exited" control event (the holder process is already gone)
			// and the session status would stay stuck on "running" forever.
			// We skip the callback when stopped == true so that intentional
			// shutdowns (Stop / sendCodex) keep their existing flow, and when
			// disconnected == true because the holder is still alive and the
			// next server must be able to reconnect to it (#717).
			sp.mu.RLock()
			stopped := sp.stopped || sp.disconnected
			cb := sp.onProcessExit
			sp.mu.RUnlock()
			if !stopped && cb != nil {
				var exitErr error
				if err == io.EOF {
					exitErr = errHolderConnEOF
				} else {
					exitErr = fmt.Errorf("holder conn closed unexpectedly: %w", err)
				}
				cb(sp.streamOpts.SessionID, exitErr)
			}
			return
		}
		// Trim the trailing newline
		if len(line) > 0 && line[len(line)-1] == '\n' {
			line = line[:len(line)-1]
		}
		if line == "" {
			continue
		}

		// Check if this is a control message from the holder
		var ctrlMsg HolderControlMessage
		if json.Unmarshal([]byte(line), &ctrlMsg) == nil && ctrlMsg.Type == "control" {
			if ctrlMsg.Event == "error" {
				slog.Warn("holder stream: holder reported error", "content", ctrlMsg.Content, "sessionId", sp.streamOpts.SessionID)
				// Store the error so it can be included when the process exits
				sp.mu.Lock()
				sp.holderError = ctrlMsg.Content
				sp.mu.Unlock()
				continue
			}
			if ctrlMsg.Event == "exited" {
				slog.Info("holder stream: CLI process exited", "code", ctrlMsg.Code, "content", ctrlMsg.Content, "sessionId", sp.streamOpts.SessionID)
				sp.mu.RLock()
				stopped := sp.stopped || sp.disconnected
				cb := sp.onProcessExit
				holderErr := sp.holderError
				sp.mu.RUnlock()

				if !stopped && cb != nil {
					var exitErr error
					// Build error from exit code, content, and any previously reported holder error
					errMsg := ctrlMsg.Content
					if errMsg == "" && holderErr != "" {
						errMsg = holderErr
					}
					if ctrlMsg.Code != 0 {
						exitErr = &cliExitError{code: ctrlMsg.Code, msg: errMsg}
					} else if errMsg != "" {
						exitErr = fmt.Errorf("%s", errMsg)
					}
					cb(sp.streamOpts.SessionID, exitErr)
				}
				return
			}
			continue
		}

		// Capture session_id via provider
		if sid, ok := sp.provider.ParseSessionID([]byte(line)); ok {
			sp.mu.Lock()
			sp.sessionID = sid
			cb := sp.onSessionID
			sp.mu.Unlock()
			if cb != nil {
				cb(sid)
			}
		}

		// Capture model name via provider (only once)
		if !sp.modelCaptured {
			if model, ok := sp.provider.ParseModel([]byte(line)); ok {
				sp.mu.Lock()
				sp.modelCaptured = true
				cb := sp.onModel
				sp.mu.Unlock()
				if cb != nil {
					cb(model)
				}
			}
		}

		// Track background tasks and detect turn completion.
		ev := parseStreamEvent([]byte(line))
		// A turn end already loaded from the stream file (and applied by the
		// caller through ReplayedTurnEnd) must not be handled again.
		alreadyReplayed := (ev.Type == "result" || ev.Type == "turn.completed") && sp.consumeHandledTurnEndLine(line)
		if ev.Type == "system" {
			switch ev.Subtype {
			case "task_started":
				// The same task ID can be started again (e.g. a resumed
				// subagent). Forget its earlier completion so the next
				// completion is counted too (#866).
				delete(completedTaskIDs, ev.TaskID)
				sp.mu.Lock()
				prev := sp.runningTasks
				sp.runningTasks++
				sp.mu.Unlock()
				// Start periodic notification when first background task begins
				if prev == 0 {
					sp.startPeriodicNotification()
				}
			case "task_notification":
				if _, done := completedTaskIDs[ev.TaskID]; !done {
					completedTaskIDs[ev.TaskID] = struct{}{}
					sp.DecrementRunningTasks()
				}
			case "task_updated":
				// task_updated with patch.status == "completed" or "failed" signals
				// that the task is done (used by local_bash and interrupted/failed
				// local_agent tasks). Decrement runningTasks the same way
				// task_notification does.
				var patch struct {
					Status string `json:"status"`
				}
				if len(ev.Patch) > 0 {
					if err := json.Unmarshal(ev.Patch, &patch); err == nil {
						if patch.Status == "completed" || patch.Status == "failed" {
							if _, done := completedTaskIDs[ev.TaskID]; !done {
								completedTaskIDs[ev.TaskID] = struct{}{}
								sp.DecrementRunningTasks()
							}
						}
					}
				}
			}
		}
		if ev.Type == "system" && ev.Subtype == "init" {
			// The CLI emits system/init at the start of every turn, including
			// turns it starts on its own (e.g. after a background task
			// finished). Such a turn can follow a result that already set the
			// session idle, so report it to put the session back to working.
			sp.mu.RLock()
			scb := sp.onTurnStart
			sp.mu.RUnlock()
			if scb != nil {
				scb(sp.streamOpts.SessionID)
			}
		}
		if n, ok := contextTokensFromLine([]byte(line)); ok {
			sp.mu.Lock()
			sp.lastContextTokens = n
			sp.mu.Unlock()
		}
		switch ev.Type {
		case "assistant":
			// Claude puts usage in message.usage (main thread only); other
			// providers emit it at the top level.
			var au assistantUsage
			if json.Unmarshal([]byte(line), &au) == nil {
				tokens := au.Usage.InputTokens + au.Usage.CacheCreationInputTokens + au.Usage.CacheReadInputTokens
				if n, ok := assistantContextTokens([]byte(line)); ok {
					tokens = n
				}
				if tokens > 0 {
					sp.mu.Lock()
					changed := sp.contextTokens != tokens
					sp.contextTokens = tokens
					cb := sp.onContextUsage
					ct, cw := sp.contextTokens, sp.contextWindow
					sp.mu.Unlock()
					if changed && cb != nil {
						cb(sp.streamOpts.SessionID, ct, cw)
					}
				}
			}
		case "result":
			var rmu resultModelUsage
			if json.Unmarshal([]byte(line), &rmu) == nil {
				for _, entry := range rmu.ModelUsage {
					if entry.ContextWindow > 0 {
						sp.mu.Lock()
						changed := sp.contextWindow != entry.ContextWindow
						sp.contextWindow = entry.ContextWindow
						cb := sp.onContextUsage
						ct, cw := sp.contextTokens, sp.contextWindow
						sp.mu.Unlock()
						if changed && cb != nil {
							cb(sp.streamOpts.SessionID, ct, cw)
						}
						break
					}
				}
			}
			if alreadyReplayed {
				// handled from the stream file at load time
			} else if ev.Subtype == "success" {
				sp.mu.RLock()
				idle := sp.runningTasks == 0
				tcb := sp.onTurnComplete
				sp.mu.RUnlock()
				if idle && tcb != nil {
					tcb(sp.streamOpts.SessionID)
				}
			} else {
				sp.mu.RLock()
				idle := sp.runningTasks == 0
				fcb := sp.onTurnFailed
				sp.mu.RUnlock()
				if idle && fcb != nil {
					fcb(sp.streamOpts.SessionID)
				}
			}
		case "turn.completed":
			// Codex emits turn.completed when a turn finishes.
			sp.mu.RLock()
			tcb := sp.onTurnComplete
			sp.mu.RUnlock()
			if tcb != nil && !alreadyReplayed {
				tcb(sp.streamOpts.SessionID)
			}
		}

		// Normalize the line (may expand to multiple output lines, e.g. when
		// the cursor provider flushes buffered thinking text before the
		// current event).
		normalizedLines := sp.provider.NormalizeStreamLine([]byte(line))
		for _, normalized := range normalizedLines {
			if normalized == nil {
				continue
			}
			normalizedStr := string(normalized)

			// Check for transient lines (real-time only, not persisted)
			isTransient := isTransientStreamLine(normalized)

			sp.mu.Lock()
			if !isTransient {
				sp.lines = append(sp.lines, normalizedStr)
				// Note: holder already writes to JSONL file, so we don't write here
			}
			total := len(sp.lines)
			cb := sp.onNewLines
			sp.mu.Unlock()

			if cb != nil {
				cb(sp.streamOpts.SessionID, []string{normalizedStr}, total)
			}
		}
	}
}

// isTransientStreamLine reports whether a normalized stream line is
// real-time only and should not be persisted to history (sp.lines):
//   - type == "stream_event" (partial text deltas etc.)
//   - type == "system" && subtype == "thinking_tokens" (thinking progress
//     meter emitted by the claude provider; 100+ lines per session)
//   - type == "tool_progress"（実行中ツールの30秒ごとのハートビート）
//
// These lines are still broadcast to live subscribers.
func isTransientStreamLine(normalized []byte) bool {
	if len(normalized) == 0 || normalized[0] != '{' {
		return false
	}
	if typ := leadingTypeOnlyEvent(normalized); typ != "" {
		return typ == "stream_event" || typ == "tool_progress"
	}
	var peek struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
	}
	if json.Unmarshal(normalized, &peek) != nil {
		return false
	}
	if peek.Type == "stream_event" {
		return true
	}
	if peek.Type == "tool_progress" {
		return true
	}
	return peek.Type == "system" && peek.Subtype == "thinking_tokens"
}

// SessionID returns the CLI session ID.
func (sp *HolderStreamProcess) SessionID() string {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return sp.sessionID
}

// ProviderName returns the name of the provider used by this process.
func (sp *HolderStreamProcess) ProviderName() ProviderName {
	return sp.provider.Name()
}

// IsOneShot reports whether the underlying provider's CLI exits after each
// prompt (e.g. Codex/Cursor exec-style providers).
func (sp *HolderStreamProcess) IsOneShot() bool {
	return sp.provider.IsOneShot()
}

// HolderPID returns the PID of the holder process.
func (sp *HolderStreamProcess) HolderPID() int {
	return sp.holderPID
}

// SetModel updates the model used when re-spawning the CLI process.
// One-shot providers (codex/cursor) reuse streamOpts on every followup turn
// (see restartForCodex), so updating it here makes the next turn use the
// new model.
func (sp *HolderStreamProcess) SetModel(model string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.streamOpts.Model = model
}

// Model returns the model currently set in the stream options.
func (sp *HolderStreamProcess) Model() string {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return sp.streamOpts.Model
}

// SetOnSessionID sets a callback for CLI session ID capture.
func (sp *HolderStreamProcess) SetOnSessionID(fn func(cliSessionID string)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onSessionID = fn
}

// SetOnModel sets a callback for model name capture.
func (sp *HolderStreamProcess) SetOnModel(fn func(model string)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onModel = fn
}

// SetOnContextUsage sets a callback for context token usage updates.
func (sp *HolderStreamProcess) SetOnContextUsage(fn func(sessionID string, contextTokens, contextWindow int64)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onContextUsage = fn
}

// SetOnNewLines sets a callback for new stream lines.
func (sp *HolderStreamProcess) SetOnNewLines(fn func(sessionID string, newLines []string, total int)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onNewLines = fn
}

// SetOnProcessExit sets a callback for process exit.
func (sp *HolderStreamProcess) SetOnProcessExit(fn func(sessionID string, exitErr error)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onProcessExit = fn
}

// SetOnTurnFailed sets a callback for when the CLI ends a turn with an error
// result. It does not change session status; it exists so automation
// sessions can still be cleaned up after a failed turn.
func (sp *HolderStreamProcess) SetOnTurnFailed(fn func(sessionID string)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onTurnFailed = fn
}

// RunningTasks returns the number of background tasks/subagents still running.
// LastContextTokens returns the context size of the latest Claude assistant
// message (or of the latest compaction), 0 if unknown.
func (sp *HolderStreamProcess) LastContextTokens() int64 {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return sp.lastContextTokens
}

func (sp *HolderStreamProcess) RunningTasks() int {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return sp.runningTasks
}

// SetOnTurnStart sets a callback for when the CLI begins a turn (system/init).
func (sp *HolderStreamProcess) SetOnTurnStart(fn func(sessionID string)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onTurnStart = fn
}

// SetOnTurnComplete sets a callback for when the CLI completes a turn.
func (sp *HolderStreamProcess) SetOnTurnComplete(fn func(sessionID string)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onTurnComplete = fn
}

func (sp *HolderStreamProcess) SetOnHolderRestart(fn func(sessionID string, newPID int)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.onHolderRestart = fn
}

// SetNotifyInterval sets the interval for periodic background task notifications.
func (sp *HolderStreamProcess) SetNotifyInterval(d time.Duration) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.notifyInterval = d
}

// SetSendKeysFunc sets the function used to send periodic notification messages.
func (sp *HolderStreamProcess) SetSendKeysFunc(fn func(sessionID string, text string) error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.sendKeysFunc = fn
}

// Send writes a user message to the holder's socket.
func (sp *HolderStreamProcess) Send(message string) error {
	return sp.SendWithImages(message, nil)
}

// SendWithImages writes a user message with optional images via the socket.
func (sp *HolderStreamProcess) SendWithImages(message string, images []ImageData) error {
	// One-shot exec providers (Codex/Cursor) exit after each prompt and must
	// be re-spawned with --resume + the new prompt as positional arg. Both
	// share the same restart-style send path (sendCodex).
	if sp.provider.IsOneShot() {
		return sp.sendCodex(message)
	}

	return sp.sendClaude(message, images)
}

func (sp *HolderStreamProcess) sendClaude(message string, images []ImageData) error {
	var data []byte
	var err error

	if len(images) > 0 {
		type imageSource struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		}
		type contentBlock struct {
			Type   string       `json:"type"`
			Text   string       `json:"text,omitempty"`
			Source *imageSource `json:"source,omitempty"`
		}

		var content []contentBlock
		if message != "" {
			content = append(content, contentBlock{Type: "text", Text: message})
		}
		for _, img := range images {
			content = append(content, contentBlock{
				Type: "image",
				Source: &imageSource{
					Type:      "base64",
					MediaType: img.MediaType,
					Data:      img.Data,
				},
			})
		}

		msg := struct {
			Type    string `json:"type"`
			Message struct {
				Role    string         `json:"role"`
				Content []contentBlock `json:"content"`
			} `json:"message"`
		}{
			Type: "user",
		}
		msg.Message.Role = "user"
		msg.Message.Content = content

		data, err = json.Marshal(msg)
	} else {
		msg := struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		}{
			Type: "user",
		}
		msg.Message.Role = "user"
		msg.Message.Content = message

		data, err = json.Marshal(msg)
	}

	if err != nil {
		return fmt.Errorf("marshal message: %w", err)
	}

	// The holder drops input lines over its limit and reports that only
	// asynchronously, so refuse here, before anything is recorded or sent.
	if err := checkInputLineSize(len(data)); err != nil {
		return err
	}

	// Record user message in memory (holder writes to JSONL file via stdin echo)
	line := string(data)
	sp.mu.Lock()
	sp.lines = append(sp.lines, line)
	total := len(sp.lines)

	// Also write to JSONL file from server side for user messages
	// (holder only writes stdout from CLI, not stdin messages)
	sp.writeToStreamFile(line)

	cb := sp.onNewLines
	sp.mu.Unlock()

	if cb != nil {
		cb(sp.streamOpts.SessionID, []string{line}, total)
	}

	// Send to holder via socket
	_, err = fmt.Fprintf(sp.conn, "%s\n", data)
	return err
}

func (sp *HolderStreamProcess) writeToStreamFile(line string) {
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return
	}
	path := filepath.Join(streamsDir, sp.streamOpts.SessionID+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(line + "\n")
	f.Sync()
}

// sendCodex handles message sending for Codex provider via holder.
func (sp *HolderStreamProcess) sendCodex(message string) error {
	// Record the user message
	userMsg := struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}{Type: "user"}
	userMsg.Message.Role = "user"
	userMsg.Message.Content = message
	data, err := json.Marshal(userMsg)
	if err != nil {
		return fmt.Errorf("marshal message: %w", err)
	}
	line := string(data)
	sp.mu.Lock()
	sp.lines = append(sp.lines, line)
	total := len(sp.lines)
	sp.writeToStreamFile(line)
	cb := sp.onNewLines
	sp.mu.Unlock()

	if cb != nil {
		cb(sp.streamOpts.SessionID, []string{line}, total)
	}

	// For Codex, send restart control to holder (which will close stdin,
	// wait for process exit, then the holder exits).
	// After holder exits, we need to spawn a new holder with resume args.
	sp.mu.Lock()
	sp.stopped = true
	sp.mu.Unlock()

	// Send stop to current holder
	ctrlMsg, _ := json.Marshal(HolderControlMessage{
		Type:   "control",
		Action: "stop",
	})
	fmt.Fprintf(sp.conn, "%s\n", ctrlMsg)

	// Wait for holder to exit
	select {
	case <-sp.done:
	case <-time.After(10 * time.Minute):
		return fmt.Errorf("timeout waiting for codex holder to exit")
	}

	// Get CLI session ID for resume
	sp.mu.RLock()
	cliSessionID := sp.sessionID
	disconnected := sp.disconnected
	sp.mu.RUnlock()

	// The server is shutting down (Disconnect): don't spawn a new holder.
	if disconnected {
		return fmt.Errorf("stream process disconnected (server shutting down)")
	}

	if cliSessionID == "" {
		return fmt.Errorf("no CLI session ID available for %s resume", sp.provider.Name())
	}

	slog.Info("restarting one-shot provider via new holder", "provider", sp.provider.Name(), "cliSessionID", cliSessionID, "message", message)
	return sp.restartForCodex(message, cliSessionID)
}

// restartForCodex spawns a new holder for a Codex followup message.
func (sp *HolderStreamProcess) restartForCodex(message, cliSessionID string) error {
	// Copy under lock: SetModel mutates streamOpts.Model concurrently.
	sp.mu.RLock()
	opts := sp.streamOpts
	sp.mu.RUnlock()
	opts.Resume = true
	opts.CLISessionID = cliSessionID
	opts.InitialPrompt = message

	cmd := sp.provider.BuildStreamCommand(opts)
	cmd.Env = sp.provider.AppendOTelEnv(cmd.Env, 0)
	cmdArgs := append([]string{cmd.Path}, cmd.Args[1:]...)

	pid, err := SpawnHolder(opts.SessionID, cmdArgs, opts.ProjectPath, cmd.Env, sp.provider.IsOneShot())
	if err != nil {
		return fmt.Errorf("spawn holder for codex resume: %w", err)
	}

	// Verify hello-PID matches the just-spawned holder. The old holder may
	// still be alive on the same socket path during its 100ms shutdown
	// window after broadcasting "exited" — without this check the daemon
	// would silently connect to the dying old holder and never receive any
	// events from the new one. See #656.
	conn, err := ConnectToHolderExpectingPID(opts.SessionID, pid)
	if err != nil {
		// Kill the orphaned holder so it does not silently process the
		// prompt with no daemon listening, leaving the session stuck.
		if p, ferr := os.FindProcess(pid); ferr == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
		return fmt.Errorf("connect to holder for codex resume: %w", err)
	}

	sp.mu.Lock()
	sp.conn = conn
	sp.holderPID = pid
	sp.done = make(chan struct{})
	sp.stopped = false
	onRestart := sp.onHolderRestart
	sp.mu.Unlock()

	go sp.readLoop()

	if onRestart != nil {
		onRestart(opts.SessionID, pid)
	}

	return nil
}

// recordUserMessage records a user message without sending it to stdin.
func (sp *HolderStreamProcess) recordUserMessage(message string) {
	msg := struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
	}{Type: "user"}
	msg.Message.Role = "user"
	msg.Message.Content = message
	data, _ := json.Marshal(msg)
	sp.appendLine(string(data))
}

// appendLine records a line generated by agmux in memory and in the stream
// file, and notifies the new-lines observer.
func (sp *HolderStreamProcess) appendLine(line string) {
	sp.mu.Lock()
	sp.lines = append(sp.lines, line)
	total := len(sp.lines)
	sp.writeToStreamFile(line)
	cb := sp.onNewLines
	sp.mu.Unlock()

	if cb != nil {
		cb(sp.streamOpts.SessionID, []string{line}, total)
	}
}

// GetLines returns the last N lines.
func (sp *HolderStreamProcess) GetLines(limit int) []string {
	sp.mu.RLock()
	defer sp.mu.RUnlock()

	if limit <= 0 || limit >= len(sp.lines) {
		result := make([]string, len(sp.lines))
		copy(result, sp.lines)
		return result
	}

	start := len(sp.lines) - limit
	result := make([]string, limit)
	copy(result, sp.lines[start:])
	return result
}

// GetLinesAfter returns lines added after the given index.
func (sp *HolderStreamProcess) GetLinesAfter(after int) ([]string, int) {
	sp.mu.RLock()
	defer sp.mu.RUnlock()

	total := len(sp.lines)
	if after >= total {
		return nil, total
	}
	if after < 0 {
		after = 0
	}
	result := make([]string, total-after)
	copy(result, sp.lines[after:])
	return result, total
}

// GetLinesBefore returns up to limit lines that precede the given index,
// along with the start index of the returned page and the current total.
func (sp *HolderStreamProcess) GetLinesBefore(before, limit int) ([]string, int, int) {
	sp.mu.RLock()
	defer sp.mu.RUnlock()

	page, start := PageLinesBefore(sp.lines, before, limit)
	result := make([]string, len(page))
	copy(result, page)
	return result, start, len(sp.lines)
}

// TotalLines returns the total number of lines.
func (sp *HolderStreamProcess) TotalLines() int {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return len(sp.lines)
}

// ClearLines clears the in-memory lines buffer.
func (sp *HolderStreamProcess) ClearLines() {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.lines = nil
}

// stopPeriodicNotification cancels the periodic notification goroutine if running.
func (sp *HolderStreamProcess) stopPeriodicNotification() {
	sp.mu.Lock()
	cancel := sp.notifyCancel
	sp.notifyCancel = nil
	sp.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// startPeriodicNotification starts a goroutine that periodically sends a message
// to the parent session to trigger Claude Code to poll for background task completion.
func (sp *HolderStreamProcess) startPeriodicNotification() {
	if sp.notifyInterval <= 0 {
		return
	}

	// Stop any existing notification goroutine first
	sp.stopPeriodicNotification()

	ctx, cancel := context.WithCancel(context.Background())
	sp.mu.Lock()
	sp.notifyCancel = cancel
	sp.mu.Unlock()

	go func() {
		startTime := time.Now()
		ticker := time.NewTicker(sp.notifyInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				elapsed := time.Since(startTime).Truncate(time.Minute)
				sp.mu.RLock()
				sid := sp.streamOpts.SessionID
				tasks := sp.runningTasks
				fn := sp.sendKeysFunc
				sp.mu.RUnlock()

				if tasks > 0 && fn != nil {
					msg := fmt.Sprintf("バックグラウンドタスク実行中: %v経過", elapsed)
					if err := fn(sid, msg); err != nil {
						slog.Warn("periodic notification: sendKeys failed", "sessionId", sid, "error", err)
					}
				}
			case <-ctx.Done():
				return
			case <-sp.done:
				return
			}
		}
	}()
}

// holderStopGracePeriod is how long Stop waits for the holder to exit after
// sending the stop command before killing its process group.
var holderStopGracePeriod = 5 * time.Second

// killHolderProcessGroup SIGKILLs the holder's process group (holder + CLI).
// The group kill is only used when pid really leads its own group (holders are
// spawned with Setsid, so PGID == PID) and that group is not the daemon's own;
// pid <= 1 is never signalled (kill(0) / kill(-1) would hit the daemon's group
// or every process). Otherwise only the holder itself is killed, so Stop's wait
// for the holder to exit still completes.
func killHolderProcessGroup(pid int) {
	if pid <= 1 {
		return
	}
	pgid, err := syscall.Getpgid(pid)
	if err == nil && pgid == pid && pgid != syscall.Getpgrp() {
		err = syscall.Kill(-pid, syscall.SIGKILL)
		if err == nil {
			return
		}
		slog.Warn("kill holder process group failed, killing holder only", "pid", pid, "error", err)
	} else {
		slog.Warn("holder is not a process group leader, killing holder only", "pid", pid, "pgid", pgid, "error", err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		slog.Warn("kill holder failed", "pid", pid, "error", err)
	}
}

// Stop sends a stop command to the holder.
func (sp *HolderStreamProcess) Stop() {
	sp.stopPeriodicNotification()

	sp.mu.Lock()
	sp.stopped = true
	sp.mu.Unlock()

	// Send stop control message
	ctrlMsg, _ := json.Marshal(HolderControlMessage{
		Type:   "control",
		Action: "stop",
	})
	fmt.Fprintf(sp.conn, "%s\n", ctrlMsg)

	// Wait for holder to exit
	select {
	case <-sp.done:
	case <-time.After(holderStopGracePeriod):
		// Force kill the holder's whole process group. Killing only the
		// holder leaves the CLI (its child, in the same group because the
		// holder is spawned with Setsid) running as an orphan that keeps
		// working and calling agmux with no one recording its output.
		// Skip the kill if the holder was already reaped: its PID may now
		// belong to an unrelated process.
		if IsHolderAlive(sp.holderPID) {
			slog.Warn("holder did not exit gracefully, killing process group", "pid", sp.holderPID)
			killHolderProcessGroup(sp.holderPID)
		}
		<-sp.done
	}

	sp.conn.Close()
}

// Disconnect closes the daemon's socket to the holder without stopping it.
// It is used on server shutdown: the holder keeps running and the next server
// reconnects to it, so the read loop must not report the resulting read error
// as a process exit (which would mark the session exited and clear
// holder_pid, making the reaper kill the holder as an orphan; see #717).
// The returned channel is closed once the read loop has finished.
func (sp *HolderStreamProcess) Disconnect() <-chan struct{} {
	sp.stopPeriodicNotification()

	sp.mu.Lock()
	sp.disconnected = true
	conn := sp.conn
	done := sp.done
	sp.mu.Unlock()

	conn.Close()
	return done
}

// Done returns a channel that is closed when the holder's CLI process exits.
func (sp *HolderStreamProcess) Done() <-chan struct{} {
	sp.mu.RLock()
	defer sp.mu.RUnlock()
	return sp.done
}

// IsExited returns true if the holder's CLI process has exited.
func (sp *HolderStreamProcess) IsExited() bool {
	sp.mu.RLock()
	ch := sp.done
	sp.mu.RUnlock()
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// DecrementRunningTasks decrements the running task counter and stops periodic
// notifications if no tasks remain. Called when a task is manually dismissed.
func (sp *HolderStreamProcess) DecrementRunningTasks() {
	sp.mu.Lock()
	if sp.runningTasks > 0 {
		sp.runningTasks--
	}
	remaining := sp.runningTasks
	sp.mu.Unlock()
	if remaining == 0 {
		sp.stopPeriodicNotification()
	}
}

package session

// SessionService defines the interface for session management operations.
// Both the CLI and Server use this interface to interact with sessions,
// ensuring consistent behavior regardless of the access path.
type SessionService interface {
	// List returns all sessions.
	List() ([]Session, error)
	// Get returns a session by ID.
	Get(id string) (*Session, error)
	// Create creates a new session.
	Create(name, projectPath, prompt string, worktree bool, opts ...CreateOpts) (*Session, error)
	// Duplicate creates a copy of an existing session.
	Duplicate(id string) (*Session, error)
	// Fork creates a new session by forking an existing session's conversation history.
	Fork(id string, preserveContext bool, initialPrompt string) (*Session, error)
	// Stop stops a running session.
	Stop(id string) error
	// Archive stops the session and marks it archived (no-op if already archived).
	Archive(id string) error
	// Delete deletes a session.
	Delete(id string) error

	// SendKeys sends text to a session.
	SendKeys(id string, text string) error
	// SendKeysWithImages sends text and images to a session.
	SendKeysWithImages(id string, text string, images []ImageData) error

	// Reconnect restarts the CLI process for an existing session.
	Reconnect(id string) error
	// Restart stops the existing holder and spawns a new one with --resume,
	// preserving the conversation history.
	Restart(id string) error
	// Clear resets the session context.
	Clear(id string) error

	// UpdateStatus updates the session status.
	UpdateStatus(id string, status Status) error
	// MarkWorkingIfWaitingInput sets the session to working only when it is
	// waiting_input, and reports whether it changed.
	MarkWorkingIfWaitingInput(id string) (bool, error)
	// MarkRead records that the user has seen the session now (#859).
	MarkRead(id string) error
	// IsUnread reports whether the session has a completed turn the user has
	// not seen yet (#859).
	IsUnread(id string) bool
	// Rename sets the session name explicitly (disables auto-titling).
	Rename(id, name string) error
	// SetOnNameChange sets a callback fired after a session's name changes.
	SetOnNameChange(fn func(sessionID, name string))
	// UpdateContext updates the session's current task and goal.
	UpdateContext(id string, currentTask, goal string) error
	// SwitchModel updates the session's model and applies it to any running
	// CLI process.
	SwitchModel(id string, model string) error

	// CreateGoal creates a new goal for a session.
	CreateGoal(id string, currentTask, goal string, subgoal bool) error
	// CompleteGoal completes the current goal and returns the result.
	// report is an optional completion report string.
	CompleteGoal(id string, report string) (*CompleteGoalResult, error)

	// GetStreamLines returns stream lines for a session.
	GetStreamLines(id string, limit int) ([]string, int, error)
	// GetStreamLinesAfter returns stream lines added after the given index.
	GetStreamLinesAfter(id string, after int) ([]string, int, error)
	// GetStreamLinesBefore returns up to limit lines preceding the given index,
	// the start index of the returned page and the total line count.
	GetStreamLinesBefore(id string, before, limit int) ([]string, int, int, error)

	// SystemPrompt returns the system prompt used for sessions.
	SystemPrompt() string

	// CreateController creates or returns the singleton controller session.
	CreateController(projectPath string) (*Session, error)

	// SetOnNewLines sets a callback for real-time stream updates.
	SetOnNewLines(fn func(sessionID string, newLines []string, total int))

	// SetOnSessionEnd sets a callback fired when a session is stopped, deleted,
	// or becomes paused/exited/archived (may fire repeatedly; be idempotent).
	SetOnSessionEnd(fn func(sessionID string))

	// SetOnStatusChange sets a callback for real-time session status changes.
	SetOnStatusChange(fn func(sessionID string, status Status, lastError string))

	// SetOnContextUsage sets a callback for real-time context token usage updates.
	SetOnContextUsage(fn func(sessionID string, contextTokens, contextWindow int64))

	// IsStreamProcessAlive returns true if a stream process exists and has not exited.
	IsStreamProcessAlive(id string) bool

	// RecoverStreamProcesses restarts stream processes for all working sessions.
	RecoverStreamProcesses()
	// ReapOrphanHolders terminates holder processes that are no longer
	// referenced by this instance (see #681). Call after RecoverStreamProcesses.
	ReapOrphanHolders()
	// StopAllStreamProcesses gracefully stops all running stream processes.
	StopAllStreamProcesses()
	// SetCodexCommand sets the codex command for the manager.
	SetCodexCommand(cmd string)
	// SetCursorCommand sets the cursor agent command for the manager.
	SetCursorCommand(cmd string)
	// SetCursorDefaultModel configures the default model used for Cursor sessions
	// when no explicit model is provided.
	SetCursorDefaultModel(model string)

	// ListRecentProjects returns recently used project paths.
	ListRecentProjects(limit int) ([]RecentProject, error)

	// ManagedHolderPIDs returns the PIDs of all holder processes currently managed.
	ManagedHolderPIDs() []int

	// DismissTask writes a dismissed event to the JSONL stream for the given task.
	DismissTask(sessionID, taskID string) error

	// ListBackgroundTasks returns the persisted background tasks for the session.
	ListBackgroundTasks(sessionID string) ([]BackgroundTask, error)
	// AnnotateSubagentOwnedTaskLines marks task_* system lines of
	// subagent-owned tasks with "owned_by_subagent":true.
	AnnotateSubagentOwnedTaskLines(sessionID string, lines []string) []string
}

// Verify Manager implements SessionService at compile time.
var _ SessionService = (*Manager)(nil)

package session

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/myuon/agmux/internal/db"
)

// BackgroundTask mirrors the frontend ActiveTask shape and represents
// a long-running agent / tool task detected from the JSONL stream.
type BackgroundTask struct {
	TaskID          string                   `json:"taskId"`
	TaskType        string                   `json:"taskType"`
	AgentID         string                   `json:"agentId,omitempty"`
	ToolUseID       string                   `json:"toolUseId,omitempty"`
	Description     string                   `json:"description,omitempty"`
	StartedAt       string                   `json:"startedAt,omitempty"`
	LastToolName    string                   `json:"lastToolName,omitempty"`
	LastToolInput   interface{}              `json:"lastToolInput,omitempty"`
	Output          string                   `json:"output,omitempty"`
	Usage           *BackgroundTaskUsage     `json:"usage,omitempty"`
	// OwnedBySubagent is true when the task was started by a subagent rather
	// than the main agent (task_started.owned_by_subagent). Such tasks are
	// excluded from List.
	OwnedBySubagent bool `json:"ownedBySubagent,omitempty"`
}

// BackgroundTaskUsage tracks token usage reported in task_progress events.
type BackgroundTaskUsage struct {
	InputTokens  *int `json:"inputTokens,omitempty"`
	OutputTokens *int `json:"outputTokens,omitempty"`
}

// BackgroundTaskStore manages background_tasks rows in SQLite.
// Detection mirrors frontend `extractActiveTasks` in
// frontend/src/models/stream.ts.
type BackgroundTaskStore struct {
	db *sql.DB
	// mu guards the in-memory pendingToolUseInputs map.
	mu sync.Mutex
	// applyMu serializes ApplyLine to make read-modify-write
	// (`getTask` -> merge progress -> `upsertTask`) safe across goroutines.
	// Holding this around the SQL calls is acceptable: lines arrive from a
	// single holder reader in the common case, and concurrent rebuild +
	// live-update paths are rare and per-session.
	applyMu sync.Mutex
	// pendingToolUseInputs tracks recent tool_use blocks per session by id
	// so that when a task_started event references a tool_use_id we can
	// resolve the tool name / input. Keyed by sessionID, then tool_use_id.
	pendingToolUseInputs map[string]map[string]toolUseRef
}

type toolUseRef struct {
	name  string
	input interface{}
	at    time.Time
}

// NewBackgroundTaskStore creates a store backed by the given SQLite DB.
func NewBackgroundTaskStore(db *sql.DB) *BackgroundTaskStore {
	return &BackgroundTaskStore{
		db:                   db,
		pendingToolUseInputs: make(map[string]map[string]toolUseRef),
	}
}

// rawStreamLine is the minimal shape we need from each JSONL line.
type rawStreamLine struct {
	Type            string                 `json:"type"`
	Subtype         string                 `json:"subtype"`
	TaskID          string                 `json:"task_id"`
	TaskType        string                 `json:"task_type"`
	OwnedBySubagent bool                   `json:"owned_by_subagent"`
	SpawnDepth      int                    `json:"spawn_depth"`
	ParentTaskID    string                 `json:"parent_task_id"`
	AgentID         string                 `json:"agent_id"`
	ToolUse         string                 `json:"tool_use_id"`
	Desc            string                 `json:"description"`
	Status          string                 `json:"status"`
	Time            string                 `json:"timestamp"`
	LastTool        string                 `json:"last_tool_name"`
	LastIn          json.RawMessage        `json:"last_tool_input"`
	Output          string                 `json:"output"`
	Usage           map[string]json.Number `json:"usage"`
	Patch           json.RawMessage        `json:"patch"`
	Message         *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type assistantBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// ApplyLine inspects one JSONL line for the given session and updates the
// background_tasks table accordingly. It is a no-op if the line is not
// task-related. Errors are returned but the caller is expected to log them
// and continue (the JSONL file remains the source of truth for replay).
func (s *BackgroundTaskStore) ApplyLine(sessionID string, line []byte) error {
	// Serialize to make read-modify-write of a task row race-free when
	// multiple goroutines feed lines for the same session (e.g. RebuildFromJSONL
	// vs live `onNewLines`).
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	return s.applyLine(s.db, sessionID, line)
}

// taskDB is the part of *sql.DB / *sql.Conn used to update task rows, so a
// rebuild can run many lines in one transaction.
type taskDB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// applyLine is ApplyLine on q. The caller must hold applyMu.
func (s *BackgroundTaskStore) applyLine(q taskDB, sessionID string, line []byte) error {
	if len(line) == 0 || line[0] != '{' {
		return nil
	}
	var ev rawStreamLine
	if err := json.Unmarshal(line, &ev); err != nil {
		return nil
	}
	// A subagent spawned by another subagent (spawn_depth >= 2) carries
	// parent_task_id instead of owned_by_subagent, but it is equally not
	// the main agent's task.
	if isNestedSubagentTask(ev.SpawnDepth, ev.ParentTaskID) {
		ev.OwnedBySubagent = true
	}

	// 1. Track tool_use inputs from assistant messages so task_started can
	//    resolve `lastToolName` / `lastToolInput` via tool_use_id.
	if ev.Type == "assistant" && ev.Message != nil {
		var blocks []assistantBlock
		if err := json.Unmarshal(ev.Message.Content, &blocks); err == nil {
			for _, b := range blocks {
				if b.Type == "tool_use" && b.ID != "" {
					// Mirror frontend: skip tool_use blocks with null/missing input
					// when remembering inputs so task_started doesn't resolve to nil.
					if !isJSONNullOrEmpty(b.Input) {
						var input interface{}
						if err := json.Unmarshal(b.Input, &input); err == nil {
							s.rememberToolUse(sessionID, b.ID, b.Name, input)
						}
					}
					// TaskStop tool calls explicitly remove tasks
					if b.Name == "TaskStop" && len(b.Input) > 0 {
						var stop struct {
							TaskID string `json:"task_id"`
						}
						if err := json.Unmarshal(b.Input, &stop); err == nil && stop.TaskID != "" {
							_ = s.deleteTask(q, sessionID, stop.TaskID)
						}
					}
				}
			}
		}
		return nil
	}

	if ev.Type != "system" {
		return nil
	}

	switch ev.Subtype {
	case "task_started":
		if ev.TaskID == "" {
			return nil
		}
		taskType := ev.TaskType
		if taskType == "" {
			taskType = "unknown"
		}
		task := BackgroundTask{
			TaskID:          ev.TaskID,
			TaskType:        taskType,
			AgentID:         ev.AgentID,
			ToolUseID:       ev.ToolUse,
			Description:     ev.Desc,
			StartedAt:       ev.Time,
			OwnedBySubagent: ev.OwnedBySubagent,
		}
		if ev.ToolUse != "" {
			if name, input, ok := s.lookupToolUse(sessionID, ev.ToolUse); ok {
				task.LastToolName = name
				task.LastToolInput = input
			}
		}
		// A task_started always begins a fresh run. The CLI may reuse the same
		// task_id (e.g. a resumed subagent), so drop any earlier row, including
		// its tombstone and stale history/output, before inserting.
		if _, err := q.ExecContext(context.Background(),
			`DELETE FROM background_tasks WHERE session_id = ? AND task_id = ?`,
			sessionID, ev.TaskID,
		); err != nil {
			return fmt.Errorf("reset background task: %w", err)
		}
		return s.upsertTask(q, sessionID, task)

	case "task_progress":
		if ev.TaskID == "" {
			return nil
		}
		existing, err := s.getTask(q, sessionID, ev.TaskID)
		if err != nil {
			return err
		}
		if existing == nil {
			taskType := ev.TaskType
			if taskType == "" {
				taskType = "unknown"
			}
			existing = &BackgroundTask{
				TaskID:          ev.TaskID,
				TaskType:        taskType,
				AgentID:         ev.AgentID,
					OwnedBySubagent: ev.OwnedBySubagent,
			}
		}
		if ev.OwnedBySubagent {
			existing.OwnedBySubagent = true
		}
		if ev.Desc != "" {
			existing.Description = ev.Desc
		}
		if ev.ToolUse != "" {
			existing.ToolUseID = ev.ToolUse
		}
		if ev.LastTool != "" {
			existing.LastToolName = ev.LastTool
		}
		if len(ev.LastIn) > 0 {
			var input interface{}
			if err := json.Unmarshal(ev.LastIn, &input); err == nil {
				existing.LastToolInput = input
			}
		}
		if ev.Output != "" {
			existing.Output = ev.Output
		}
		if len(ev.Usage) > 0 {
			usage := &BackgroundTaskUsage{}
			if v, ok := ev.Usage["input_tokens"]; ok {
				if n, err := v.Int64(); err == nil {
					i := int(n)
					usage.InputTokens = &i
				}
			}
			if v, ok := ev.Usage["output_tokens"]; ok {
				if n, err := v.Int64(); err == nil {
					i := int(n)
					usage.OutputTokens = &i
				}
			}
			existing.Usage = usage
		}
		return s.upsertTask(q, sessionID, *existing)

	case "task_notification":
		if ev.TaskID == "" {
			return nil
		}
		return s.deleteTask(q, sessionID, ev.TaskID)

	case "task_updated":
		if ev.TaskID == "" {
			return nil
		}
		var patch struct {
			Status string `json:"status"`
		}
		if len(ev.Patch) > 0 {
			if err := json.Unmarshal(ev.Patch, &patch); err == nil {
				if patch.Status == "completed" || patch.Status == "failed" {
					return s.deleteTask(q, sessionID, ev.TaskID)
				}
			}
		}
	}

	return nil
}

// isJSONNullOrEmpty reports whether the raw JSON value is empty or the
// literal `null`. Used to mirror the frontend's `b.input != null` guard.
func isJSONNullOrEmpty(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	// Trim whitespace by hand: rawStreamLine fields are well-formed JSON values
	// emitted by encoding/json, so a trimmed comparison is enough.
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			continue
		}
		// Compare the next 4 bytes to "null".
		if c == 'n' && len(raw)-i >= 4 && string(raw[i:i+4]) == "null" {
			return true
		}
		return false
	}
	return true
}

// List returns the current background tasks for the given session, ordered
// by started_at ascending (oldest first), to match frontend insertion order.
// Dismissed tasks (logical delete) are excluded.
func (s *BackgroundTaskStore) List(sessionID string) ([]BackgroundTask, error) {
	rows, err := s.db.Query(
		`SELECT task_id, task_type, agent_id, description, started_at,
		        last_tool_name, last_tool_input, output,
		        usage_input_tokens, usage_output_tokens,
		        tool_use_id
		 FROM background_tasks
		 WHERE session_id = ? AND dismissed_at IS NULL
		   AND COALESCE(owned_by_subagent, 0) = 0
		 ORDER BY started_at ASC, task_id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("list background tasks: %w", err)
	}
	defer rows.Close()

	var tasks []BackgroundTask
	for rows.Next() {
		var t BackgroundTask
		var agentID, desc, startedAt, lastToolName, lastToolInput, output sql.NullString
		var inTok, outTok sql.NullInt64
		var toolUseID sql.NullString
		if err := rows.Scan(
			&t.TaskID, &t.TaskType, &agentID, &desc, &startedAt,
			&lastToolName, &lastToolInput, &output,
			&inTok, &outTok,
			&toolUseID,
		); err != nil {
			return nil, fmt.Errorf("scan background task: %w", err)
		}
		if agentID.Valid {
			t.AgentID = agentID.String
		}
		if toolUseID.Valid {
			t.ToolUseID = toolUseID.String
		}
		if desc.Valid {
			t.Description = desc.String
		}
		if startedAt.Valid {
			t.StartedAt = startedAt.String
		}
		if lastToolName.Valid {
			t.LastToolName = lastToolName.String
		}
		if lastToolInput.Valid && lastToolInput.String != "" {
			var v interface{}
			if err := json.Unmarshal([]byte(lastToolInput.String), &v); err == nil {
				t.LastToolInput = v
			}
		}
		if output.Valid {
			t.Output = output.String
		}
		if inTok.Valid || outTok.Valid {
			u := &BackgroundTaskUsage{}
			if inTok.Valid {
				v := int(inTok.Int64)
				u.InputTokens = &v
			}
			if outTok.Valid {
				v := int(outTok.Int64)
				u.OutputTokens = &v
			}
			t.Usage = u
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if tasks == nil {
		tasks = []BackgroundTask{}
	}
	return tasks, nil
}

// Dismiss marks a task row as dismissed (logical delete). The row is kept
// in the DB as a tombstone so that a delayed task_progress event for the
// same task_id cannot resurrect it via UPSERT.
func (s *BackgroundTaskStore) Dismiss(sessionID, taskID string) error {
	return dismissTask(s.db, sessionID, taskID)
}

func dismissTask(q taskDB, sessionID, taskID string) error {
	res, err := q.ExecContext(context.Background(),
		`UPDATE background_tasks
		 SET dismissed_at = CURRENT_TIMESTAMP
		 WHERE session_id = ? AND task_id = ? AND dismissed_at IS NULL`,
		sessionID, taskID,
	)
	if err != nil {
		return fmt.Errorf("dismiss background task: %w", err)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		// No existing row: insert a tombstone so a later delayed task_progress
		// event cannot recreate the task.
		_, err = q.ExecContext(context.Background(),
			`INSERT OR IGNORE INTO background_tasks (
				session_id, task_id, task_type, dismissed_at, updated_at
			 ) VALUES (?, ?, 'unknown', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
			sessionID, taskID,
		)
		if err != nil {
			return fmt.Errorf("insert dismiss tombstone: %w", err)
		}
	}
	return nil
}

// RebuildFromJSONL clears the existing rows for the session and replays all
// JSONL lines after `clearOffset`. Used after server start / holder reconnect
// so the DB reflects the current state of background tasks even before any
// new live lines arrive.
func (s *BackgroundTaskStore) RebuildFromJSONL(sessionID string, clearOffset int64) error {
	if err := s.ClearSession(sessionID); err != nil {
		return err
	}
	streamsDir, err := db.StreamsDir()
	if err != nil {
		return err
	}
	path := filepath.Join(streamsDir, sessionID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	if clearOffset > 0 {
		if _, err := f.Seek(clearOffset, 0); err != nil {
			return err
		}
	}
	reader := NewStreamLineReader(f, sessionID, "stream-file:background-tasks")
	batch := make([][]byte, 0, rebuildBatchLines)
	for {
		line, oversized, err := reader.Next()
		if err != nil {
			s.applyBatch(sessionID, batch)
			if err == io.EOF {
				return nil
			}
			return err
		}
		if oversized || !mayAffectTasks(line) {
			continue // oversized lines are skipped (warned by the reader)
		}
		batch = append(batch, bytes.Clone(line))
		if len(batch) == rebuildBatchLines {
			s.applyBatch(sessionID, batch)
			batch = batch[:0]
		}
	}
}

// rebuildBatchLines is the number of lines RebuildFromJSONL applies per
// transaction. It is kept small so other DB writers are not blocked for long.
const rebuildBatchLines = 500

// mayAffectTasks cheaply rules out lines that applyLine ignores, so a rebuild
// does not decode every line of a large stream file. False positives are fine.
func mayAffectTasks(line []byte) bool {
	return bytes.Contains(line, []byte(`"task_`)) || bytes.Contains(line, []byte(`"tool_use"`))
}

// applyBatch applies lines in one transaction. Errors of single lines are
// ignored, as the rest of the stream is still worth replaying.
func (s *BackgroundTaskStore) applyBatch(sessionID string, lines [][]byte) {
	if len(lines) == 0 {
		return
	}
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	ctx := context.Background()
	var q taskDB = s.db
	if conn, err := s.db.Conn(ctx); err == nil {
		defer conn.Close()
		// IMMEDIATE: applyLine reads before it writes, and a deferred
		// transaction fails without waiting for busy_timeout if another
		// connection writes in between. Without a transaction the lines are
		// applied one by one.
		if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err == nil {
			q = conn
			defer func() {
				if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
					slog.Warn("background task rebuild: commit failed", "sessionId", sessionID, "error", err)
					_, _ = conn.ExecContext(ctx, "ROLLBACK")
				}
			}()
		}
	}
	for _, line := range lines {
		_ = s.applyLine(q, sessionID, line)
	}
}

// ClearSession removes all background task rows for the session, used on
// session clear / restart.
func (s *BackgroundTaskStore) ClearSession(sessionID string) error {
	_, err := s.db.Exec(`DELETE FROM background_tasks WHERE session_id = ?`, sessionID)
	if err != nil {
		return fmt.Errorf("clear background tasks: %w", err)
	}
	s.mu.Lock()
	delete(s.pendingToolUseInputs, sessionID)
	s.mu.Unlock()
	return nil
}

func (s *BackgroundTaskStore) rememberToolUse(sessionID, id, name string, input interface{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.pendingToolUseInputs[sessionID]
	if !ok {
		m = make(map[string]toolUseRef)
		s.pendingToolUseInputs[sessionID] = m
	}
	m[id] = toolUseRef{name: name, input: input, at: time.Now()}
	// Cap memory growth: if we exceed 256 entries, trim the oldest.
	if len(m) > 256 {
		var oldestID string
		var oldestAt time.Time
		for k, v := range m {
			if oldestID == "" || v.at.Before(oldestAt) {
				oldestID = k
				oldestAt = v.at
			}
		}
		delete(m, oldestID)
	}
}

func (s *BackgroundTaskStore) lookupToolUse(sessionID, id string) (string, interface{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.pendingToolUseInputs[sessionID]
	if !ok {
		return "", nil, false
	}
	ref, ok := m[id]
	if !ok {
		return "", nil, false
	}
	return ref.name, ref.input, true
}

func (s *BackgroundTaskStore) getTask(q taskDB, sessionID, taskID string) (*BackgroundTask, error) {
	row := q.QueryRowContext(context.Background(),
		`SELECT task_id, task_type, agent_id, description, started_at,
		        last_tool_name, last_tool_input, output,
		        usage_input_tokens, usage_output_tokens,
		        tool_use_id, COALESCE(owned_by_subagent, 0)
		 FROM background_tasks
		 WHERE session_id = ? AND task_id = ? AND dismissed_at IS NULL`,
		sessionID, taskID,
	)
	var t BackgroundTask
	var agentID, desc, startedAt, lastToolName, lastToolInput, output sql.NullString
	var inTok, outTok sql.NullInt64
	var toolUseID sql.NullString
	err := row.Scan(
		&t.TaskID, &t.TaskType, &agentID, &desc, &startedAt,
		&lastToolName, &lastToolInput, &output,
		&inTok, &outTok,
		&toolUseID, &t.OwnedBySubagent,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if agentID.Valid {
		t.AgentID = agentID.String
	}
	if toolUseID.Valid {
		t.ToolUseID = toolUseID.String
	}
	if desc.Valid {
		t.Description = desc.String
	}
	if startedAt.Valid {
		t.StartedAt = startedAt.String
	}
	if lastToolName.Valid {
		t.LastToolName = lastToolName.String
	}
	if lastToolInput.Valid && lastToolInput.String != "" {
		var v interface{}
		if err := json.Unmarshal([]byte(lastToolInput.String), &v); err == nil {
			t.LastToolInput = v
		}
	}
	if output.Valid {
		t.Output = output.String
	}
	if inTok.Valid || outTok.Valid {
		u := &BackgroundTaskUsage{}
		if inTok.Valid {
			v := int(inTok.Int64)
			u.InputTokens = &v
		}
		if outTok.Valid {
			v := int(outTok.Int64)
			u.OutputTokens = &v
		}
		t.Usage = u
	}
	return &t, nil
}

func (s *BackgroundTaskStore) upsertTask(q taskDB, sessionID string, t BackgroundTask) error {
	var lastInputJSON sql.NullString
	if t.LastToolInput != nil {
		b, err := json.Marshal(t.LastToolInput)
		if err == nil {
			lastInputJSON = sql.NullString{String: string(b), Valid: true}
		}
	}
	var inTok, outTok sql.NullInt64
	if t.Usage != nil {
		if t.Usage.InputTokens != nil {
			inTok = sql.NullInt64{Int64: int64(*t.Usage.InputTokens), Valid: true}
		}
		if t.Usage.OutputTokens != nil {
			outTok = sql.NullInt64{Int64: int64(*t.Usage.OutputTokens), Valid: true}
		}
	}
	// Skip if the task has been dismissed (tombstone present) so a delayed
	// task_progress event cannot resurrect a dismissed row.
	_, err := q.ExecContext(context.Background(),
		`INSERT INTO background_tasks (
			session_id, task_id, task_type, agent_id, description, started_at,
			last_tool_name, last_tool_input, output,
			usage_input_tokens, usage_output_tokens,
			tool_use_id, owned_by_subagent, updated_at
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(session_id, task_id) DO UPDATE SET
			task_type = excluded.task_type,
			agent_id = excluded.agent_id,
			description = excluded.description,
			started_at = COALESCE(NULLIF(excluded.started_at, ''), background_tasks.started_at),
			last_tool_name = excluded.last_tool_name,
			last_tool_input = excluded.last_tool_input,
			output = excluded.output,
			usage_input_tokens = excluded.usage_input_tokens,
			usage_output_tokens = excluded.usage_output_tokens,
			tool_use_id = COALESCE(NULLIF(excluded.tool_use_id, ''), background_tasks.tool_use_id),
			owned_by_subagent = MAX(excluded.owned_by_subagent, COALESCE(background_tasks.owned_by_subagent, 0)),
			updated_at = CURRENT_TIMESTAMP
		 WHERE background_tasks.dismissed_at IS NULL`,
		sessionID, t.TaskID, t.TaskType,
		nullableString(t.AgentID), nullableString(t.Description), nullableString(t.StartedAt),
		nullableString(t.LastToolName), lastInputJSON, nullableString(t.Output),
		inTok, outTok,
		nullableString(t.ToolUseID), boolToInt(t.OwnedBySubagent),
	)
	if err != nil {
		return fmt.Errorf("upsert background task: %w", err)
	}
	return nil
}

func (s *BackgroundTaskStore) deleteTask(q taskDB, sessionID, taskID string) error {
	// Use tombstone (logical delete) instead of physical DELETE so that a
	// delayed task_progress arriving after task_notification cannot resurrect
	// the task via upsertTask's INSERT path (which guards on dismissed_at IS NULL).
	return dismissTask(q, sessionID, taskID)
}

// isNestedSubagentTask reports whether a task_* event belongs to a subagent
// launched from inside another subagent. The CLI marks such tasks with
// spawn_depth >= 2 and parent_task_id rather than owned_by_subagent.
func isNestedSubagentTask(spawnDepth int, parentTaskID string) bool {
	return spawnDepth >= 2 || parentTaskID != ""
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SubagentOwnedTaskIDs returns the set of task_ids in the session that were
// started by a subagent. Dismissed / completed rows are included so that
// task_notification lines arriving after the task finished can still be
// recognised.
func (s *BackgroundTaskStore) SubagentOwnedTaskIDs(sessionID string) (map[string]struct{}, error) {
	rows, err := s.db.Query(
		`SELECT task_id FROM background_tasks
		 WHERE session_id = ? AND COALESCE(owned_by_subagent, 0) = 1`,
		sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("query subagent-owned tasks: %w", err)
	}
	defer rows.Close()
	set := make(map[string]struct{})
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		set[id] = struct{}{}
	}
	return set, rows.Err()
}

// AnnotateSubagentOwnedTaskLines injects `"owned_by_subagent":true` into
// system task_* lines whose task_id is in `owned`. CLI emits the flag only on
// task_started; task_progress / task_notification / task_updated lack it, so
// the frontend cannot otherwise tell them apart from main-agent tasks. The
// input slice is not modified; a new slice is returned only when needed.
func AnnotateSubagentOwnedTaskLines(lines []string, owned map[string]struct{}) []string {
	if len(owned) == 0 {
		return lines
	}
	var out []string
	for i, line := range lines {
		annotated, changed := annotateTaskLine(line, owned)
		if !changed {
			continue
		}
		if out == nil {
			out = make([]string, len(lines))
			copy(out, lines)
		}
		out[i] = annotated
	}
	if out == nil {
		return lines
	}
	return out
}

func annotateTaskLine(line string, owned map[string]struct{}) (string, bool) {
	if len(line) < 2 || line[0] != '{' || !strings.Contains(line, `"task_id"`) {
		return line, false
	}
	var ev struct {
		Type            string `json:"type"`
		Subtype         string `json:"subtype"`
		TaskID          string `json:"task_id"`
		OwnedBySubagent bool   `json:"owned_by_subagent"`
	}
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		return line, false
	}
	if ev.Type != "system" || !strings.HasPrefix(ev.Subtype, "task_") || ev.TaskID == "" || ev.OwnedBySubagent {
		return line, false
	}
	if _, ok := owned[ev.TaskID]; !ok {
		return line, false
	}
	return `{"owned_by_subagent":true,` + line[1:], true
}

func nullableString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

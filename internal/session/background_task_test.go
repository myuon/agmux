package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/myuon/agmux/internal/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestBgStore(t *testing.T) *BackgroundTaskStore {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	sqlDB, err := db.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return NewBackgroundTaskStore(sqlDB)
}

func TestBackgroundTaskStore_TaskStartedAddsTask(t *testing.T) {
	store := newTestBgStore(t)

	// task_started system event
	line := `{"type":"system","subtype":"task_started","task_id":"t1","task_type":"local_agent","agent_id":"a1","description":"do thing","timestamp":"2025-01-01T00:00:00Z"}`
	require.NoError(t, store.ApplyLine("sess-1", []byte(line)))

	tasks, err := store.List("sess-1")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "t1", tasks[0].TaskID)
	assert.Equal(t, "local_agent", tasks[0].TaskType)
	assert.Equal(t, "a1", tasks[0].AgentID)
	assert.Equal(t, "do thing", tasks[0].Description)
	assert.Equal(t, "2025-01-01T00:00:00Z", tasks[0].StartedAt)
}

func TestBackgroundTaskStore_TaskNotificationRemovesTask(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t1","task_type":"local_bash"}`)))
	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_notification","task_id":"t1","status":"completed"}`)))
	tasks, err = store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

func TestBackgroundTaskStore_TaskProgressUpdatesFields(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent","timestamp":"2025-01-01T00:00:00Z"}`)))

	progress := `{"type":"system","subtype":"task_progress","task_id":"t","description":"phase 2","last_tool_name":"Bash","last_tool_input":{"command":"ls"},"output":"some","usage":{"input_tokens":100,"output_tokens":50},"timestamp":"2025-01-01T00:01:00Z"}`
	require.NoError(t, store.ApplyLine("s", []byte(progress)))

	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	task := tasks[0]
	assert.Equal(t, "phase 2", task.Description)
	assert.Equal(t, "Bash", task.LastToolName)
	assert.Equal(t, "some", task.Output)
	require.NotNil(t, task.Usage)
	require.NotNil(t, task.Usage.InputTokens)
	assert.Equal(t, 100, *task.Usage.InputTokens)
	require.NotNil(t, task.Usage.OutputTokens)
	assert.Equal(t, 50, *task.Usage.OutputTokens)
}

func TestBackgroundTaskStore_TaskStartedResolvesToolUseInput(t *testing.T) {
	store := newTestBgStore(t)

	// First an assistant message with a tool_use of name "Agent"
	assistant := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu1","name":"Agent","input":{"prompt":"hi"}}]}}`
	require.NoError(t, store.ApplyLine("s", []byte(assistant)))

	// Then a task_started referring to that tool_use_id
	started := `{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent","tool_use_id":"tu1"}`
	require.NoError(t, store.ApplyLine("s", []byte(started)))

	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "Agent", tasks[0].LastToolName)
	require.NotNil(t, tasks[0].LastToolInput)
	assert.Equal(t, "tu1", tasks[0].ToolUseID)

	// A later task_progress without tool_use_id must keep the stored id
	progress := `{"type":"system","subtype":"task_progress","task_id":"t","last_tool_name":"Bash"}`
	require.NoError(t, store.ApplyLine("s", []byte(progress)))
	tasks, err = store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "tu1", tasks[0].ToolUseID)
}

func TestBackgroundTaskStore_TaskStopRemovesTask(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent"}`)))

	// Assistant calls TaskStop tool
	stop := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu","name":"TaskStop","input":{"task_id":"t"}}]}}`
	require.NoError(t, store.ApplyLine("s", []byte(stop)))

	tasks, err := store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

func TestBackgroundTaskStore_DismissRemovesTask(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent"}`)))
	require.NoError(t, store.Dismiss("s", "t"))

	tasks, err := store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

func TestBackgroundTaskStore_ListIsEmptyForUnknownSession(t *testing.T) {
	store := newTestBgStore(t)
	tasks, err := store.List("missing")
	require.NoError(t, err)
	assert.NotNil(t, tasks)
	assert.Len(t, tasks, 0)
}

func TestBackgroundTaskStore_ClearSessionDropsAllTasks(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t1","task_type":"local_agent"}`)))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t2","task_type":"local_agent"}`)))

	require.NoError(t, store.ClearSession("s"))

	tasks, err := store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

func TestBackgroundTaskStore_NonTaskLinesAreIgnored(t *testing.T) {
	store := newTestBgStore(t)

	// Various non-task lines should not error and not produce rows.
	for _, line := range []string{
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"system","subtype":"init"}`,
		`{"type":"result","subtype":"success"}`,
		`not json`,
		``,
	} {
		require.NoError(t, store.ApplyLine("s", []byte(line)))
	}
	tasks, err := store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

// TestBackgroundTaskStore_DismissedTaskIsNotResurrected verifies that a
// delayed task_progress event for a dismissed task does not bring the row
// back. The frontend / API List() must continue to hide the task.
func TestBackgroundTaskStore_DismissedTaskIsNotResurrected(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent"}`)))
	require.NoError(t, store.Dismiss("s", "t"))

	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 0)

	// Late-arriving task_progress event for the same task_id must not
	// resurrect the dismissed row.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_progress","task_id":"t","description":"late","last_tool_name":"Bash"}`)))
	tasks, err = store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0, "dismissed task must not be resurrected by late task_progress")

	// A fresh task_started for the same id revives it as a new task.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent"}`)))
	tasks, err = store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 1, "re-started task must be shown again")
}

func TestBackgroundTaskStore_RestartedTaskWithSameIDIsListed(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"x","task_type":"local_agent","run_id":"r1"}`)))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_progress","task_id":"x","last_tool_name":"Bash"}`)))
	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	require.Equal(t, "Bash", tasks[0].LastToolName)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_notification","task_id":"x","status":"completed"}`)))
	tasks, err = store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 0)

	// Same task_id starts again with a different run_id.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"x","task_type":"local_agent","run_id":"r2"}`)))
	tasks, err = store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "x", tasks[0].TaskID)
	assert.Empty(t, tasks[0].LastToolName)
}

func TestBackgroundTaskStore_LateProgressAfterCompletionIsNotResurrected(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"x","task_type":"local_agent"}`)))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_notification","task_id":"x","status":"completed"}`)))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_progress","task_id":"x","last_tool_name":"Bash"}`)))
	tasks, err := store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

// TestBackgroundTaskStore_DismissBeforeAnyTaskStarted creates a tombstone
// for an unknown task_id and verifies that a subsequent task_started still
// creates the task (a start always begins a fresh run).
func TestBackgroundTaskStore_DismissBeforeAnyTaskStarted(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.Dismiss("s", "t"))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent"}`)))

	tasks, err := store.List("s")
	require.NoError(t, err)
	assert.Len(t, tasks, 1)
}

// TestBackgroundTaskStore_ConcurrentApplyLine simulates two goroutines
// (e.g. RebuildFromJSONL and a live onNewLines callback) appending
// task_progress entries concurrently. Serialization keeps the read-modify-write
// of the task row consistent: the final row reflects one of the last updates.
func TestBackgroundTaskStore_ConcurrentApplyLine(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent"}`)))

	const N = 50
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < N; i++ {
			line := fmt.Sprintf(`{"type":"system","subtype":"task_progress","task_id":"t","last_tool_name":"A%d","description":"d"}`, i)
			_ = store.ApplyLine("s", []byte(line))
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < N; i++ {
			line := fmt.Sprintf(`{"type":"system","subtype":"task_progress","task_id":"t","last_tool_name":"B%d","description":"d"}`, i)
			_ = store.ApplyLine("s", []byte(line))
		}
	}()
	wg.Wait()

	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	last := tasks[0].LastToolName
	assert.True(t, last == fmt.Sprintf("A%d", N-1) || last == fmt.Sprintf("B%d", N-1),
		"unexpected last tool name %q", last)
}

// TestBackgroundTaskStore_RebuildMatchesApplyLine checks that the batched
// rebuild yields the same tasks as applying the lines one by one, with task
// events spread over several batches and unrelated lines in between.
func TestBackgroundTaskStore_RebuildMatchesApplyLine(t *testing.T) {
	store := newTestBgStore(t)
	t.Setenv("HOME", t.TempDir())
	streamsDir, err := db.StreamsDir()
	require.NoError(t, err)

	var lines []string
	for i := 0; i < rebuildBatchLines; i++ {
		lines = append(lines,
			`{"type":"user","message":{"role":"user","content":"hello"}}`,
			fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu%d","name":"Bash","input":{"command":"c%d"}}]}}`, i, i),
			fmt.Sprintf(`{"type":"system","subtype":"task_started","task_id":"t%03d","task_type":"local_bash","tool_use_id":"tu%d","description":"d"}`, i, i),
			fmt.Sprintf(`{"type":"system","subtype":"task_progress","task_id":"t%03d","description":"p%d"}`, i, i),
		)
		switch i % 4 {
		case 0:
			lines = append(lines, fmt.Sprintf(`{"type":"system","subtype":"task_notification","task_id":"t%03d"}`, i))
		case 1:
			lines = append(lines, fmt.Sprintf(`{"type":"system","subtype":"task_updated","task_id":"t%03d","patch":{"status":"completed"}}`, i))
		case 2:
			lines = append(lines, fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"stop%d","name":"TaskStop","input":{"task_id":"t%03d"}}]}}`, i, i))
		}
	}
	for _, l := range lines {
		require.NoError(t, store.ApplyLine("live", []byte(l)))
	}
	require.NoError(t, os.WriteFile(filepath.Join(streamsDir, "rebuilt.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	require.NoError(t, store.RebuildFromJSONL("rebuilt", 0))

	want, err := store.List("live")
	require.NoError(t, err)
	got, err := store.List("rebuilt")
	require.NoError(t, err)
	require.Len(t, want, rebuildBatchLines/4)
	assert.Equal(t, want, got)
}

// TestBackgroundTaskStore_RebuildFromJSONL writes a JSONL file with
// task events, runs RebuildFromJSONL with various clearOffset values,
// and asserts the resulting DB state matches the replayed segment.
func TestBackgroundTaskStore_RebuildFromJSONL(t *testing.T) {
	store := newTestBgStore(t)

	// RebuildFromJSONL reads from db.StreamsDir(), so point HOME at the
	// test temp dir to isolate file IO.
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	streamsDir, err := db.StreamsDir()
	require.NoError(t, err)
	jsonlPath := filepath.Join(streamsDir, "sess.jsonl")

	earlyLine := `{"type":"system","subtype":"task_started","task_id":"t-early","task_type":"local_agent","description":"early"}` + "\n"
	lateStarted := `{"type":"system","subtype":"task_started","task_id":"t-late","task_type":"local_agent","description":"late"}` + "\n"
	lateProgress := `{"type":"system","subtype":"task_progress","task_id":"t-late","last_tool_name":"Bash","description":"step"}` + "\n"

	contents := []byte(earlyLine + lateStarted + lateProgress)
	require.NoError(t, os.WriteFile(jsonlPath, contents, 0o644))

	// Full replay (offset 0) should yield two tasks.
	require.NoError(t, store.RebuildFromJSONL("sess", 0))
	tasks, err := store.List("sess")
	require.NoError(t, err)
	require.Len(t, tasks, 2)

	// Replay starting from after the early line should yield only the late task.
	offset := int64(len(earlyLine))
	require.NoError(t, store.RebuildFromJSONL("sess", offset))
	tasks, err = store.List("sess")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "t-late", tasks[0].TaskID)
	assert.Equal(t, "Bash", tasks[0].LastToolName)

	// Missing JSONL file must not error.
	require.NoError(t, os.Remove(jsonlPath))
	require.NoError(t, store.RebuildFromJSONL("sess", 0))
	tasks, err = store.List("sess")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
}

// TestBackgroundTaskStore_PendingToolUseInputsCap verifies the 256-entry
// cap on the pendingToolUseInputs map keeps the oldest entries from
// growing unbounded.
func TestBackgroundTaskStore_PendingToolUseInputsCap(t *testing.T) {
	store := newTestBgStore(t)

	for i := 0; i < 300; i++ {
		line := fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"id-%d","name":"Tool","input":{"k":%d}}]}}`, i, i)
		require.NoError(t, store.ApplyLine("s", []byte(line)))
	}

	store.mu.Lock()
	got := len(store.pendingToolUseInputs["s"])
	store.mu.Unlock()
	assert.LessOrEqual(t, got, 256, "pending tool_use map must be capped to 256 entries")
	assert.Greater(t, got, 0)
}

// TestBackgroundTaskStore_NullToolUseInputIsIgnored mirrors the frontend
// behavior of skipping tool_use blocks whose input is null.
func TestBackgroundTaskStore_NullToolUseInputIsIgnored(t *testing.T) {
	store := newTestBgStore(t)

	// tool_use with input: null should not register a pending input.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu","name":"Agent","input":null}]}}`)))

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"t","task_type":"local_agent","tool_use_id":"tu"}`)))
	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Empty(t, tasks[0].LastToolName, "null input must not resolve to a lastToolName")
	assert.Nil(t, tasks[0].LastToolInput)
}

func TestBackgroundTaskStore_SubagentOwnedTaskExcludedFromList(t *testing.T) {
	store := newTestBgStore(t)

	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"main","task_type":"local_bash","description":"main bash"}`)))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"agent","task_type":"local_agent","description":"agent"}`)))
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"sub","owned_by_subagent":true,"tool_use_id":"toolu_sub","task_type":"local_bash","description":"npm run lint"}`)))
	// task_progress for the subagent task lacks the flag; it must be kept.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_progress","task_id":"sub","last_tool_name":"Bash","description":"step"}`)))

	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 2)
	ids := []string{tasks[0].TaskID, tasks[1].TaskID}
	assert.ElementsMatch(t, []string{"main", "agent"}, ids)

	owned, err := store.SubagentOwnedTaskIDs("s")
	require.NoError(t, err)
	assert.Equal(t, map[string]struct{}{"sub": {}}, owned)

	// After completion (logical delete) the task must still be recognised as
	// subagent-owned so the task_notification line can be annotated.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_notification","task_id":"sub","tool_use_id":"toolu_sub","status":"completed"}`)))
	owned, err = store.SubagentOwnedTaskIDs("s")
	require.NoError(t, err)
	assert.Contains(t, owned, "sub")
}

func TestBackgroundTaskStore_RebuildFromJSONLKeepsSubagentFlag(t *testing.T) {
	store := newTestBgStore(t)
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	streamsDir, err := db.StreamsDir()
	require.NoError(t, err)
	contents := `{"type":"system","subtype":"task_started","task_id":"sub","owned_by_subagent":true,"task_type":"local_bash"}` + "\n" +
		`{"type":"system","subtype":"task_notification","task_id":"sub","status":"completed"}` + "\n" +
		`{"type":"system","subtype":"task_started","task_id":"sub2","owned_by_subagent":true,"task_type":"local_bash"}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(streamsDir, "sess.jsonl"), []byte(contents), 0o644))

	require.NoError(t, store.RebuildFromJSONL("sess", 0))
	tasks, err := store.List("sess")
	require.NoError(t, err)
	assert.Len(t, tasks, 0)
	owned, err := store.SubagentOwnedTaskIDs("sess")
	require.NoError(t, err)
	assert.Equal(t, map[string]struct{}{"sub": {}, "sub2": {}}, owned)
}

func TestAnnotateSubagentOwnedTaskLines(t *testing.T) {
	owned := map[string]struct{}{"sub": {}}
	lines := []string{
		`{"type":"system","subtype":"task_notification","task_id":"sub","status":"completed"}`,
		`{"type":"system","subtype":"task_notification","task_id":"main","status":"completed"}`,
		`{"type":"system","subtype":"task_started","task_id":"sub","owned_by_subagent":true}`,
		`{"type":"assistant","task_id":"sub"}`,
		`not json`,
	}
	orig := append([]string(nil), lines...)
	out := AnnotateSubagentOwnedTaskLines(lines, owned)

	require.Len(t, out, len(lines))
	assert.Equal(t, `{"owned_by_subagent":true,"type":"system","subtype":"task_notification","task_id":"sub","status":"completed"}`, out[0])
	assert.Equal(t, lines[1], out[1])
	assert.Equal(t, lines[2], out[2], "already-flagged line must not be duplicated")
	assert.Equal(t, lines[3], out[3])
	assert.Equal(t, lines[4], out[4])
	assert.Equal(t, orig, lines, "input slice must not be modified")

	// Empty set: returns input as-is.
	assert.Equal(t, lines, AnnotateSubagentOwnedTaskLines(lines, nil))
}

func TestBackgroundTaskStore_NestedSubagentIsSubagentOwned(t *testing.T) {
	store := newTestBgStore(t)
	// A subagent launched by the main agent (spawn_depth 1) is the main agent's task.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"child","tool_use_id":"toolu_child","task_type":"local_agent","spawn_depth":1,"description":"child"}`)))
	// A subagent launched by that subagent carries spawn_depth 2 and
	// parent_task_id but no owned_by_subagent.
	require.NoError(t, store.ApplyLine("s", []byte(`{"type":"system","subtype":"task_started","task_id":"grandchild","tool_use_id":"toolu_gc","task_type":"local_agent","spawn_depth":2,"parent_task_id":"child","description":"grandchild"}`)))

	tasks, err := store.List("s")
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	assert.Equal(t, "child", tasks[0].TaskID)

	owned, err := store.SubagentOwnedTaskIDs("s")
	require.NoError(t, err)
	assert.Equal(t, map[string]struct{}{"grandchild": {}}, owned)

	out := AnnotateSubagentOwnedTaskLines([]string{
		`{"type":"system","subtype":"task_notification","task_id":"grandchild","status":"completed"}`,
	}, owned)
	assert.Equal(t, `{"owned_by_subagent":true,"type":"system","subtype":"task_notification","task_id":"grandchild","status":"completed"}`, out[0])
}

package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

func AgmuxDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	dir := filepath.Join(home, ".agmux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create dir: %w", err)
	}
	return dir, nil
}

func DefaultDBPath() (string, error) {
	dir, err := AgmuxDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "agmux.db"), nil
}

// DBPathForPort returns the DB file path based on the port number.
// For the default port (4321), it returns ~/.agmux/agmux.db (backward compatible).
// For other ports, it returns ~/.agmux/agmux-<port>.db.
func DBPathForPort(port int) (string, error) {
	dir, err := AgmuxDir()
	if err != nil {
		return "", err
	}
	if port == 4321 {
		return filepath.Join(dir, "agmux.db"), nil
	}
	return filepath.Join(dir, fmt.Sprintf("agmux-%d.db", port)), nil
}

func StreamsDir() (string, error) {
	dir, err := AgmuxDir()
	if err != nil {
		return "", err
	}
	streamsDir := filepath.Join(dir, "streams")
	if err := os.MkdirAll(streamsDir, 0o755); err != nil {
		return "", fmt.Errorf("create streams dir: %w", err)
	}
	return streamsDir, nil
}

func ControllerDir() (string, error) {
	dir, err := AgmuxDir()
	if err != nil {
		return "", err
	}
	controllerDir := filepath.Join(dir, "controller")
	if err := os.MkdirAll(controllerDir, 0o755); err != nil {
		return "", fmt.Errorf("create controller dir: %w", err)
	}
	return controllerDir, nil
}

func WorkspaceDir(sessionID string) (string, error) {
	dir, err := AgmuxDir()
	if err != nil {
		return "", err
	}
	workspaceDir := filepath.Join(dir, "workspaces", sessionID)
	if err := os.MkdirAll(workspaceDir, 0o755); err != nil {
		return "", fmt.Errorf("create workspace dir: %w", err)
	}
	return workspaceDir, nil
}

// busyTimeoutMs is how long a statement waits for another connection's lock
// before failing with "database is locked". The driver default (5s) was
// exceeded under heavy load, dropping writes such as the CLI session ID.
const busyTimeoutMs = 30000

func Open(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", fmt.Sprintf("%s?_journal_mode=WAL&_busy_timeout=%d", dbPath, busyTimeoutMs))
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS sessions (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			project_path TEXT NOT NULL,
			initial_prompt TEXT,
			tmux_session TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'working',
			type TEXT NOT NULL DEFAULT 'worker',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		DROP TABLE IF EXISTS daemon_actions;
	`)
	if err != nil {
		return err
	}

	// Migration: add type column if missing (for existing databases)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN type TEXT NOT NULL DEFAULT 'worker'`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add output_mode column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN output_mode TEXT NOT NULL DEFAULT 'stream'`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: update all terminal sessions to stream (terminal mode removed)
	_, _ = db.Exec(`UPDATE sessions SET output_mode = 'stream' WHERE output_mode = 'terminal'`)

	// Migration: add current_task column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN current_task TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add goal column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN goal TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add goals (JSON array) column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN goals TEXT NOT NULL DEFAULT '[]'`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add provider column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN provider TEXT NOT NULL DEFAULT 'claude'`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add cli_session_id column if missing (for Codex session resume)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN cli_session_id TEXT NOT NULL DEFAULT ''`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add model column if missing (for model selection)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN model TEXT NOT NULL DEFAULT ''`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add last_error column if missing (for error display)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN last_error TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add system_prompt column if missing (for per-session system prompt)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN system_prompt TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add parent_session_id column if missing (for fork tracking)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN parent_session_id TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add holder_pid column if missing (for holder process tracking)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN holder_pid INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add clear_offset column if missing (byte offset for JSONL clear point)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN clear_offset INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: remove UNIQUE constraint from tmux_session (no longer used)
	// SQLite doesn't support DROP CONSTRAINT, so we recreate the table
	{
		var hasUnique bool
		row := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='sessions'`)
		var createSQL string
		if err := row.Scan(&createSQL); err == nil {
			hasUnique = strings.Contains(createSQL, "tmux_session") && strings.Contains(createSQL, "UNIQUE")
		}
		if hasUnique {
			_, err = db.Exec(`
				CREATE TABLE sessions_new (
					id TEXT PRIMARY KEY,
					name TEXT NOT NULL,
					project_path TEXT NOT NULL,
					initial_prompt TEXT,
					tmux_session TEXT NOT NULL DEFAULT '',
					status TEXT NOT NULL DEFAULT 'working',
					type TEXT NOT NULL DEFAULT 'worker',
					created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
					updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
					output_mode TEXT NOT NULL DEFAULT 'stream',
					current_task TEXT,
					goal TEXT,
					goals TEXT NOT NULL DEFAULT '[]',
					provider TEXT NOT NULL DEFAULT 'claude',
					cli_session_id TEXT NOT NULL DEFAULT '',
					model TEXT NOT NULL DEFAULT ''
				);
				INSERT INTO sessions_new SELECT id, name, project_path, initial_prompt, tmux_session, status, type, created_at, updated_at, output_mode, current_task, goal, goals, provider, cli_session_id, model FROM sessions;
				DROP TABLE sessions;
				ALTER TABLE sessions_new RENAME TO sessions;
			`)
			if err != nil {
				return fmt.Errorf("migrate tmux_session unique: %w", err)
			}
		}
	}

	// Migration: create otel_metrics table
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS otel_metrics (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			value REAL NOT NULL,
			attributes TEXT NOT NULL DEFAULT '{}',
			resource_attributes TEXT NOT NULL DEFAULT '{}',
			session_id TEXT,
			timestamp DATETIME NOT NULL,
			received_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}

	// Migration: create otel_events table
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS otel_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			body TEXT NOT NULL DEFAULT '{}',
			attributes TEXT NOT NULL DEFAULT '{}',
			resource_attributes TEXT NOT NULL DEFAULT '{}',
			session_id TEXT,
			timestamp DATETIME NOT NULL,
			received_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}

	// Migration: create indexes for otel tables
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_metrics_name ON otel_metrics(name)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_metrics_session ON otel_metrics(session_id)`)
	// Per-session cost/token lookups (loop reports, timeline) filter on both
	// session_id and name. Without this the planner picks idx_otel_metrics_name
	// and scans every cost row (seconds on a large DB).
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_metrics_session_name ON otel_metrics(session_id, name)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_metrics_timestamp ON otel_metrics(timestamp)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_events_name ON otel_events(name)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_events_session ON otel_events(session_id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_otel_events_timestamp ON otel_events(timestamp)`)

	// Migration: backfill session_id from event attributes where missing
	_, _ = db.Exec(`
		UPDATE otel_events
		SET session_id = json_extract(attributes, '$."session.id"')
		WHERE (session_id IS NULL OR session_id = '')
		  AND json_extract(attributes, '$."session.id"') IS NOT NULL
		  AND json_extract(attributes, '$."session.id"') != ''
	`)

	// Migration: update old status values to new ones
	_, err = db.Exec(`UPDATE sessions SET status = 'working' WHERE status IN ('running', 'waiting', 'error')`)
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE sessions SET status = 'idle' WHERE status = 'done'`)
	if err != nil {
		return err
	}

	// Migration: convert deprecated status values to new ones
	_, err = db.Exec(`UPDATE sessions SET status = 'paused' WHERE status = 'stopped'`)
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE sessions SET status = 'waiting_input' WHERE status IN ('question_waiting', 'alignment_needed')`)
	if err != nil {
		return err
	}

	// Migration: add role_template column if missing (for tracking which template was used)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN role_template TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: create notifications table
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS notifications (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			message TEXT NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_notifications_session ON notifications(session_id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_notifications_created ON notifications(created_at)`)

	// Migration: add conversation_started column if missing
	// This tracks whether at least one full conversation turn has been completed.
	// When false, auto-recovery must not use --resume (conversation doesn't exist in Claude yet).
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN conversation_started INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	// Backfill: sessions with a non-empty cli_session_id and initial_prompt are assumed to have started.
	_, _ = db.Exec(`UPDATE sessions SET conversation_started = 1 WHERE cli_session_id != '' AND initial_prompt != '' AND initial_prompt IS NOT NULL`)

	// Migration: add ephemeral_timeout_seconds column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN ephemeral_timeout_seconds INTEGER`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add completion_report column if missing
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN completion_report TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: create background_tasks table
	// Tracks long-running tasks (agent / tool background tasks) detected from JSONL stream.
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS background_tasks (
			session_id TEXT NOT NULL,
			task_id TEXT NOT NULL,
			task_type TEXT NOT NULL DEFAULT 'unknown',
			agent_id TEXT,
			description TEXT,
			started_at TEXT,
			last_tool_name TEXT,
			last_tool_input TEXT,
			output TEXT,
			usage_input_tokens INTEGER,
			usage_output_tokens INTEGER,
			-- tool_call_history is no longer written or read (#877); kept for
			-- compatibility with existing databases.
			tool_call_history TEXT NOT NULL DEFAULT '[]',
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (session_id, task_id)
		)
	`)
	if err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_background_tasks_session ON background_tasks(session_id)`)

	// Migration: add dismissed_at column for logical delete.
	// Physical delete + UPSERT could resurrect a dismissed task when a delayed
	// task_progress event arrived. With dismissed_at set, the row stays in the
	// DB as a tombstone and List/UPSERT skip it.
	_, err = db.Exec(`ALTER TABLE background_tasks ADD COLUMN dismissed_at DATETIME`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add tool_use_id column to background_tasks.
	// Links an agent task to the Agent/Task tool_use that spawned it so the
	// UI can show the subagent thread (lines with parent_tool_use_id = id).
	_, err = db.Exec(`ALTER TABLE background_tasks ADD COLUMN tool_use_id TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add owned_by_subagent column to background_tasks.
	// Set from task_started.owned_by_subagent so tasks spawned inside a
	// subagent (e.g. a Bash run by the subagent) can be hidden from the main
	// agent's Running Tasks list and timeline.
	_, err = db.Exec(`ALTER TABLE background_tasks ADD COLUMN owned_by_subagent INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add automation_id column to sessions (marks sessions created by an automation)
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN automation_id TEXT`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add pending_model column to sessions.
	// Holds a model switch requested while a turn was in progress; it is
	// applied (and cleared) once the turn completes. Empty means no reservation.
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN pending_model TEXT NOT NULL DEFAULT ''`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: add name_source column to sessions (#770).
	// 'manual'     : name chosen explicitly (never auto-renamed)
	// 'default'    : Web UI default name; auto-titled from the first user message
	// 'generating' : auto-title generation in flight
	// 'auto'       : name generated automatically
	// Existing rows default to 'manual' so they are never renamed retroactively.
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN name_source TEXT NOT NULL DEFAULT 'manual'`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: created_by_session_id on sessions (#805). The session (from
	// AGMUX_SESSION_ID) that created this session; used to attach it to the
	// creator's project when the creator is a project coordinator.
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN created_by_session_id TEXT NOT NULL DEFAULT ''`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: read/unread state of sessions (#859). Both are Unix
	// milliseconds; 0 means never. A session is unread when its last turn
	// completed after the user last opened it. Existing rows start at 0/0,
	// i.e. read, so the migration does not light up every old session.
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN last_turn_completed_at INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN last_read_at INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: auto_stop_armed on sessions (#872). 1 = an Automation run that
	// is still armed to stop and archive itself when its turn ends; 0 = not
	// armed (non-automation session, or disarmed by user interaction / Stop).
	// Persisted so the armed state survives an agmux restart. Existing rows
	// default to 0 so past runs are never stopped retroactively.
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN auto_stop_armed INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: projects table (#805, experimental "projects"). A project is
	// implied by sessions.project_path; a row exists only to record its
	// coordinator.
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS projects (
			path TEXT PRIMARY KEY,
			coordinator_session_id TEXT NOT NULL DEFAULT '',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}

	// Migration: projects.explicit (#823). 1 = the coordinator was set by hand
	// (PUT) and wins over the automatic choice; 0 = automatic, recomputed.
	_, err = db.Exec(`ALTER TABLE projects ADD COLUMN explicit INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: create automations table
	// trigger_type is 'interval' (trigger_value = Go duration, e.g. "30m")
	// or 'cron' (trigger_value = standard 5-field cron expression).
	// project_path is NULL/'' for automations that run in the controller area.
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS automations (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			prompt TEXT NOT NULL,
			trigger_type TEXT NOT NULL,
			trigger_value TEXT NOT NULL,
			project_path TEXT,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}

	// Migration: add model column to automations. Empty means the provider
	// default model.
	_, err = db.Exec(`ALTER TABLE automations ADD COLUMN model TEXT NOT NULL DEFAULT ''`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: loop safety valves. max_runs 0 = unlimited, until NULL = no deadline.
	_, err = db.Exec(`ALTER TABLE automations ADD COLUMN max_runs INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	_, err = db.Exec(`ALTER TABLE automations ADD COLUMN until DATETIME`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: loop watchdog (#784). watch_metric / watch_direction select the
	// metric watched for stagnation; watchdog_notified is a JSON map of
	// condition kind -> newest run id already notified (duplicate suppression).
	for _, col := range []string{
		`watch_metric TEXT NOT NULL DEFAULT ''`,
		`watch_direction TEXT NOT NULL DEFAULT ''`,
		`watchdog_notified TEXT NOT NULL DEFAULT ''`,
	} {
		_, err = db.Exec(`ALTER TABLE automations ADD COLUMN ` + col)
		if err != nil && !isAlterTableDuplicate(err) {
			return err
		}
	}

	// Migration: watch_target (#828), optional goal of the watched metric.
	_, err = db.Exec(`ALTER TABLE automations ADD COLUMN watch_target REAL`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: created_by_session_id on automations (#805).
	_, err = db.Exec(`ALTER TABLE automations ADD COLUMN created_by_session_id TEXT NOT NULL DEFAULT ''`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: create automation_runs table (execution history)
	// status: 'success' | 'skipped' | 'error'. session_id is set on success.
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS automation_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			automation_id TEXT NOT NULL,
			fired_at DATETIME NOT NULL,
			session_id TEXT,
			status TEXT NOT NULL,
			message TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return err
	}
	// pending_at_fire: pending loop task count when the run fired (-1 = unknown).
	_, err = db.Exec(`ALTER TABLE automation_runs ADD COLUMN pending_at_fire INTEGER NOT NULL DEFAULT -1`)
	if err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_automation_runs_automation ON automation_runs(automation_id)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_automation_runs_fired ON automation_runs(fired_at)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_sessions_automation ON sessions(automation_id)`)

	// Migration: create automation_tasks table (remaining-task list of a loop,
	// experimental feature "loops").
	// status: 'pending' | 'in_progress' | 'done' | 'failed'
	// created_by: 'user' | 'agent'. attempts counts retries after an
	// in_progress task was abandoned by its run's session.
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS automation_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			automation_id TEXT NOT NULL,
			title TEXT NOT NULL,
			body TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'pending',
			run_id INTEGER,
			result TEXT NOT NULL DEFAULT '',
			created_by TEXT NOT NULL DEFAULT 'user',
			attempts INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)
	`); err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_automation_tasks_automation ON automation_tasks(automation_id, status)`)
	// Migration: source_automation_id = the automation whose session added the task
	if _, err = db.Exec(`ALTER TABLE automation_tasks ADD COLUMN source_automation_id TEXT`); err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	// Migration: create automation_run_reports table (loop_report results, one row per run)
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS automation_run_reports (
			run_id INTEGER PRIMARY KEY,
			metrics TEXT NOT NULL DEFAULT '{}',
			summary TEXT NOT NULL DEFAULT '',
			links TEXT NOT NULL DEFAULT '[]',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`); err != nil {
		return err
	}

	// Migration: create artifacts table (HTML snapshots published by sessions)
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS artifacts (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			title TEXT NOT NULL,
			created_at TEXT NOT NULL
		)
	`); err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_artifacts_session ON artifacts(session_id)`)
	// Migration: add updated_at (empty for rows never updated; readers fall back to created_at)
	if _, err = db.Exec(`ALTER TABLE artifacts ADD COLUMN updated_at TEXT NOT NULL DEFAULT ''`); err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	// Migration: data files an artifact may fetch (JSON object name → resolved
	// absolute path) and the resolved project dir they must stay inside.
	if _, err = db.Exec(`ALTER TABLE artifacts ADD COLUMN data_files TEXT NOT NULL DEFAULT ''`); err != nil && !isAlterTableDuplicate(err) {
		return err
	}
	if _, err = db.Exec(`ALTER TABLE artifacts ADD COLUMN data_root TEXT NOT NULL DEFAULT ''`); err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: pinned artifacts are listed first
	if _, err = db.Exec(`ALTER TABLE artifacts ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`); err != nil && !isAlterTableDuplicate(err) {
		return err
	}

	// Migration: create secrets table (METADATA ONLY — secret values are kept
	// in a backend such as the macOS Keychain and must never be stored here).
	// backend: 'keychain' | 'file' (| '1password' in the future, using ref).
	// allowed_projects: JSON array of project paths; empty array = all projects.
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS secrets (
			name TEXT PRIMARY KEY,
			description TEXT NOT NULL DEFAULT '',
			backend TEXT NOT NULL,
			ref TEXT NOT NULL DEFAULT '',
			allowed_projects TEXT NOT NULL DEFAULT '[]',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			last_used_at TEXT
		)
	`); err != nil {
		return err
	}

	// Migration: create secret_usages table (audit log of secret use by
	// `agmux secret exec`). command is only argv[0]'s basename and arg_count
	// the number of remaining args — full arguments are never stored since
	// they may contain secrets. status: 'used' | 'denied'. exit_code is NULL
	// for denied attempts. Rows are kept when the secret is deleted.
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS secret_usages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			secret_name TEXT NOT NULL,
			session_id TEXT NOT NULL DEFAULT '',
			project_path TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL DEFAULT '',
			command TEXT NOT NULL DEFAULT '',
			arg_count INTEGER NOT NULL DEFAULT 0,
			exit_code INTEGER,
			status TEXT NOT NULL DEFAULT 'used',
			used_at TEXT NOT NULL
		)
	`); err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_secret_usages_name_used_at ON secret_usages(secret_name, used_at)`)

	// Migration: create choice_cards table (experimental choice_cards). Cards
	// are shown in the conversation at stream_offset; choices is a JSON array of
	// {id, label, action}. status: 'open' | 'answered' | 'dismissed'.
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS choice_cards (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			prompt TEXT NOT NULL,
			choices TEXT NOT NULL DEFAULT '[]',
			source TEXT NOT NULL DEFAULT 'agent',
			rule_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'open',
			answer TEXT NOT NULL DEFAULT '',
			stream_offset INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			answered_at TEXT
		)
	`); err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_choice_cards_session ON choice_cards(session_id, created_at)`)

	// Migration: claude_bridge_events (experimental claude_bridge, #1016).
	// One row per event the Claude CLI mod sent (mod_* columns), with agmux's
	// own stream-based estimate at receipt (agmux_*) and again a few seconds
	// later (agmux_*_after, NULL until sampled) to tell lag from real drift.
	// Times are Unix milliseconds. mod_tokens / mod_percent are NULL when the
	// CLI had no figure yet (fresh or just-compacted window).
	if _, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS claude_bridge_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			turn_id TEXT NOT NULL DEFAULT '',
			mod_at INTEGER NOT NULL DEFAULT 0,
			received_at INTEGER NOT NULL,
			mod_tokens INTEGER,
			mod_window INTEGER,
			mod_percent INTEGER,
			mod_context_error TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER,
			is_aborted INTEGER,
			reason TEXT NOT NULL DEFAULT '',
			agmux_status TEXT NOT NULL DEFAULT '',
			agmux_context_tokens INTEGER NOT NULL DEFAULT 0,
			agmux_has_process INTEGER NOT NULL DEFAULT 0,
			agmux_status_after TEXT,
			agmux_context_tokens_after INTEGER
		)
	`); err != nil {
		return err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_claude_bridge_events_received ON claude_bridge_events(received_at)`)

	return nil
}

func isAlterTableDuplicate(err error) bool {
	return err != nil && strings.Contains(err.Error(), "duplicate column name")
}

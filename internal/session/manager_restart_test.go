package session

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTranscript(t *testing.T, projectPath, cliID, content string) {
	t.Helper()
	home, _ := os.UserHomeDir()
	slug := claudeProjectSlugRe.ReplaceAllString(projectPath, "-")
	dir := filepath.Join(home, ".claude", "projects", slug)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, cliID+".jsonl"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRestart_WithoutPromptStaysIdle(t *testing.T) {
	m, db := newSwitchModelTestManager(t)
	id := "restart-idle"
	insertSwitchModelSession(t, db, id, "claude", "idle", "", 1)
	if _, err := db.Exec("UPDATE sessions SET cli_session_id = 'cli-1' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	writeTranscript(t, "/tmp", "cli-1", `{"type":"user","message":{}}`+"\n")
	attachFakeHolder(t, m, id, StreamOpts{})
	rec := newSpawnRecorder(t, m)

	if err := m.Restart(id); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if opts := rec.waitSpawn(); !opts.Resume || opts.CLISessionID != "cli-1" {
		t.Errorf("spawn opts = %+v, want resume of cli-1", opts)
	}
	var status string
	if err := db.QueryRow("SELECT status FROM sessions WHERE id = ?", id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "idle" {
		t.Errorf("status = %q, want idle", status)
	}
}

func TestRestart_MissingTranscriptRefusesAndKeepsOldProcess(t *testing.T) {
	for name, content := range map[string]string{"missing": "", "no-conversation": `{"type":"summary"}` + "\n"} {
		t.Run(name, func(t *testing.T) {
			m, db := newSwitchModelTestManager(t)
			id := "restart-notranscript"
			insertSwitchModelSession(t, db, id, "claude", "idle", "", 1)
			if _, err := db.Exec("UPDATE sessions SET cli_session_id = 'cli-2' WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
			if content != "" {
				writeTranscript(t, "/tmp", "cli-2", content)
			}
			old := attachFakeHolder(t, m, id, StreamOpts{})
			rec := newSpawnRecorder(t, m)

			if err := m.Restart(id); err == nil {
				t.Fatal("Restart succeeded, want error")
			}
			rec.assertNoSpawn()
			select {
			case <-old.stopped:
				t.Fatal("old holder was stopped")
			default:
			}
		})
	}
}

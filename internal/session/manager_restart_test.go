package session

import (
	"os"
	"path/filepath"
	"strings"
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

func TestReconnect_MissingTranscriptRefusesAndKeepsOldProcess(t *testing.T) {
	m, db := newSwitchModelTestManager(t)
	id := "reconnect-notranscript"
	insertSwitchModelSession(t, db, id, "claude", "idle", "", 1)
	if _, err := db.Exec("UPDATE sessions SET cli_session_id = 'cli-3' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	old := attachFakeHolder(t, m, id, StreamOpts{})
	rec := newSpawnRecorder(t, m)

	err := m.Reconnect(id)
	if err == nil || !strings.Contains(err.Error(), "no conversation transcript found") {
		t.Fatalf("Reconnect err = %v, want missing transcript error", err)
	}
	rec.assertNoSpawn()
	select {
	case <-old.stopped:
		t.Fatal("old holder was stopped")
	default:
	}
}

func TestSendKeysAutoRecover_MissingTranscriptReturnsError(t *testing.T) {
	m, db := newSwitchModelTestManager(t)
	id := "send-notranscript"
	insertSwitchModelSession(t, db, id, "claude", "idle", "", 1)
	if _, err := db.Exec("UPDATE sessions SET cli_session_id = 'cli-4' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	rec := newSpawnRecorder(t, m)

	err := m.SendKeys(id, "hello")
	if err == nil || !strings.Contains(err.Error(), "no conversation transcript found") {
		t.Fatalf("SendKeys err = %v, want missing transcript error", err)
	}
	rec.assertNoSpawn()
}

func TestSendKeysAutoRecover_WithTranscriptResumes(t *testing.T) {
	m, db := newSwitchModelTestManager(t)
	id := "send-transcript"
	insertSwitchModelSession(t, db, id, "claude", "idle", "", 1)
	if _, err := db.Exec("UPDATE sessions SET cli_session_id = 'cli-5' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	writeTranscript(t, "/tmp", "cli-5", `{"type":"user","message":{}}`+"\n")
	rec := newSpawnRecorder(t, m)

	_ = m.SendKeys(id, "hello")
	if opts := rec.waitSpawn(); !opts.Resume || opts.CLISessionID != "cli-5" {
		t.Errorf("spawn opts = %+v, want resume of cli-5", opts)
	}
}

package session

import (
	"database/sql"
	"log/slog"
	"testing"
)

// When send-time auto-recovery spawns a new holder, the last_error left by the
// previous holder must be cleared, as Reconnect / Restart do.
func TestRecordRespawnedHolder_ClearsLastError(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	m := &Manager{db: db, logger: slog.Default()}

	if _, err := db.Exec(`INSERT INTO sessions (id, name, project_path, status, holder_pid, last_error) VALUES ('s1', 'n', '/tmp', 'idle', 0, 'holder conn closed: EOF')`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	m.recordRespawnedHolder("s1", 4242)

	var pid int
	var lastError sql.NullString
	if err := db.QueryRow("SELECT holder_pid, last_error FROM sessions WHERE id = 's1'").Scan(&pid, &lastError); err != nil {
		t.Fatalf("query: %v", err)
	}
	if pid != 4242 {
		t.Errorf("holder_pid = %d, want 4242", pid)
	}
	if lastError.Valid {
		t.Errorf("last_error = %q, want NULL", lastError.String)
	}
}

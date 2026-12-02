package session

import (
	"testing"
	"time"
)

func TestMarkWorkingIfWaitingInput(t *testing.T) {
	cases := []struct {
		from        Status
		wantChanged bool
		wantStatus  Status
	}{
		{StatusWaitingInput, true, StatusWorking},
		{StatusIdle, false, StatusIdle},
		{StatusPaused, false, StatusPaused},
		{StatusWorking, false, StatusWorking},
	}
	for _, tc := range cases {
		t.Run(string(tc.from), func(t *testing.T) {
			m := newTestManagerFull(t)
			now := time.Now()
			_, err := m.db.Exec(
				`INSERT INTO sessions (id, name, project_path, tmux_session, status, type, output_mode, provider, model, holder_pid, created_at, updated_at)
				 VALUES ('s1', 'n', '/tmp', '', ?, 'worker', 'stream', 'claude', '', 0, ?, ?)`,
				string(tc.from), now, now)
			if err != nil {
				t.Fatal(err)
			}
			var fired []Status
			m.SetOnStatusChange(func(id string, st Status, lastError string) { fired = append(fired, st) })
			changed, err := m.MarkWorkingIfWaitingInput("s1")
			if err != nil {
				t.Fatal(err)
			}
			if changed != tc.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tc.wantChanged)
			}
			var got string
			if err := m.db.QueryRow(`SELECT status FROM sessions WHERE id='s1'`).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if Status(got) != tc.wantStatus {
				t.Errorf("status = %s, want %s", got, tc.wantStatus)
			}
			if tc.wantChanged != (len(fired) == 1) {
				t.Errorf("status change callbacks = %v", fired)
			}
		})
	}
}

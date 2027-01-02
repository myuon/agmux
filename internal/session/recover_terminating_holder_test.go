package session

import (
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"
)

// terminateHolder kills the fixture's holder process, so that the respawn does
// not wait for it, and sets up startHolderFn to count spawns.
func (f *recoverFixture) terminateHolder(t *testing.T, startErr error) chan StreamOpts {
	t.Helper()
	calls := make(chan StreamOpts, 4)
	f.m.startHolderFn = func(opts StreamOpts, _ Provider) (*HolderStreamProcess, error) {
		calls <- opts
		if startErr != nil {
			return nil, startErr
		}
		return newFakeHolder(t, opts).sp, nil
	}
	var pid int
	if err := f.m.db.QueryRow("SELECT holder_pid FROM sessions WHERE id = ?", f.id).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	_ = proc.Kill()
	_, _ = proc.Wait()
	return calls
}

func (f *recoverFixture) waitStatus(t *testing.T, want Status) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, _ := f.status(t)
		if st == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("status = %s, want %s", st, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func sendExited(t *testing.T, f *recoverFixture, code int) {
	t.Helper()
	if _, err := fmt.Fprintf(f.conn, `{"type":"control","event":"exited","code":%d,"content":"process exited with code %d"}`+"\n", code, code); err != nil {
		t.Fatal(err)
	}
}

// A holder that got SIGTERM just before the daemon restart is still alive when
// recovery reconnects to it, then exits. It must be replaced by a new holder
// instead of leaving the session exited.
func TestRecover_HolderTerminatingAtReconnect_Respawned(t *testing.T) {
	cases := map[string]func(t *testing.T, f *recoverFixture){
		"exit 143":              func(t *testing.T, f *recoverFixture) { sendExited(t, f, 143) },
		"closed without exited": func(_ *testing.T, f *recoverFixture) { f.conn.Close() },
	}
	for name, exit := range cases {
		t.Run(name, func(t *testing.T) {
			f := newRecoverFixtureArmed(t, StatusIdle, false, recUser, recAssistant, recResult)
			if err := f.m.MarkConversationStarted(f.id); err != nil {
				t.Fatal(err)
			}
			calls := f.terminateHolder(t, nil)
			exit(t, f)

			select {
			case opts := <-calls:
				if !opts.Resume || opts.CLISessionID != "cli-1" {
					t.Errorf("respawn opts: Resume=%v CLISessionID=%q, want true / cli-1", opts.Resume, opts.CLISessionID)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no new holder was started")
			}
			// Barrier: the respawn holds spawnMu until it is done.
			f.m.spawnMu.Lock()
			f.m.spawnMu.Unlock() //nolint:staticcheck // barrier

			var st string
			var lastError sql.NullString
			if err := f.m.db.QueryRow("SELECT status, last_error FROM sessions WHERE id = ?", f.id).Scan(&st, &lastError); err != nil {
				t.Fatal(err)
			}
			if Status(st) != StatusIdle || lastError.Valid {
				t.Errorf("status = %s, last_error = %q, want idle / NULL", st, lastError.String)
			}
			if !f.m.IsStreamProcessAlive(f.id) {
				t.Error("no live stream process after the respawn")
			}
		})
	}
}

// Exits that are not caused by an earlier SIGTERM keep the session exited.
func TestRecover_OtherExitAfterReconnect_StaysExited(t *testing.T) {
	cases := map[string]struct {
		code  int
		setup func(sp *HolderStreamProcess)
	}{
		"exit 1":                    {1, func(*HolderStreamProcess) {}},
		"exit 143 after the window": {143, func(sp *HolderStreamProcess) { sp.recoveredAt = time.Now().Add(-recoveryExitWindow - time.Second) }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newRecoverFixture(t, StatusIdle, recUser, recAssistant, recResult)
			calls := f.terminateHolder(t, nil)
			f.m.streamMu.Lock()
			tc.setup(f.m.streamProcesses[f.id])
			f.m.streamMu.Unlock()
			sendExited(t, f, tc.code)
			f.waitStatus(t, StatusExited)
			select {
			case <-calls:
				t.Error("a new holder was started")
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
}

func TestRecover_RespawnOfTerminatedHolderFails_Exited(t *testing.T) {
	f := newRecoverFixture(t, StatusIdle, recUser, recAssistant, recResult)
	f.terminateHolder(t, fmt.Errorf("spawn failed"))
	sendExited(t, f, 143)
	f.waitStatus(t, StatusExited)
}

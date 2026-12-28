package session

import (
	"testing"
	"time"
)

func TestContextTokensFromLine(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		want   int64
		wantOK bool
	}{
		{
			name:   "main-thread assistant message",
			line:   `{"type":"assistant","message":{"role":"assistant","usage":{"input_tokens":2,"cache_creation_input_tokens":20353,"cache_read_input_tokens":11952,"output_tokens":4}},"parent_tool_use_id":null}`,
			want:   32307,
			wantOK: true,
		},
		{
			name: "subagent assistant message is ignored",
			line: `{"type":"assistant","message":{"usage":{"input_tokens":5,"cache_read_input_tokens":90000}},"parent_tool_use_id":"toolu_1"}`,
		},
		{
			name:   "manual compact boundary",
			line:   `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":32311,"post_tokens":9102}}`,
			want:   9102,
			wantOK: true,
		},
		{
			name: "top-level usage only (not a claude assistant message)",
			line: `{"type":"assistant","usage":{"input_tokens":100}}`,
		},
		{
			name: "user message",
			line: `{"type":"user","message":{"role":"user","content":"hi"}}`,
		},
		{
			name: "broken json",
			line: `{"type":"assistant",`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := contextTokensFromLine([]byte(tc.line))
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("got (%d, %v), want (%d, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// The turn of an idle compaction keeps a read session read; a normal turn
// (no pending compaction) still makes it unread.
func TestIdleCompactTurnKeepsSessionRead(t *testing.T) {
	m, id := readStateSession(t)

	m.idleCompact.m = map[string]idleCompactPendingEntry{id: {sentAt: time.Now(), wasRead: true}}
	if err := m.UpdateStatus(id, StatusWorking); err != nil {
		t.Fatal(err)
	}
	if !m.takeIdleCompactKeepRead(id) {
		t.Fatal("pending idle compaction of a read session should keep it read")
	}
	if err := m.updateStatusKeepRead(id, StatusIdle); err != nil {
		t.Fatal(err)
	}
	if unreadOf(t, m, id) {
		t.Fatal("idle compaction turn must not make the session unread")
	}
	got, _ := m.Get(id)
	if got.Status != StatusIdle {
		t.Fatalf("status = %s, want idle", got.Status)
	}
	if m.takeIdleCompactKeepRead(id) {
		t.Fatal("pending entry must be consumed")
	}

	// Next (normal) turn: unread as usual.
	time.Sleep(2 * time.Millisecond)
	if err := m.UpdateStatus(id, StatusWorking); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateStatus(id, StatusIdle); err != nil {
		t.Fatal(err)
	}
	if !unreadOf(t, m, id) {
		t.Fatal("a normal turn should make the session unread")
	}
}

func TestTakeIdleCompactKeepRead(t *testing.T) {
	m, id := readStateSession(t)
	cases := []struct {
		name  string
		entry *idleCompactPendingEntry
		want  bool
	}{
		{"nothing pending", nil, false},
		{"session was unread", &idleCompactPendingEntry{sentAt: time.Now(), wasRead: false}, false},
		{"stale entry", &idleCompactPendingEntry{sentAt: time.Now().Add(-idleCompactPendingTTL - time.Minute), wasRead: true}, false},
		{"fresh entry of a read session", &idleCompactPendingEntry{sentAt: time.Now(), wasRead: true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m.idleCompact.m = map[string]idleCompactPendingEntry{}
			if tc.entry != nil {
				m.idleCompact.m[id] = *tc.entry
			}
			if got := m.takeIdleCompactKeepRead(id); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// SendIdleCompact never spawns a holder: without a live stream process it
// fails and leaves nothing pending.
func TestSendIdleCompactWithoutProcess(t *testing.T) {
	m, id := readStateSession(t)
	m.stopStreamProcess(id)
	if err := m.SendIdleCompact(id, 300000, 20*time.Minute); err == nil {
		t.Fatal("expected an error for a session without a stream process")
	}
	if _, ok := m.idleCompact.m[id]; ok {
		t.Fatal("nothing should be pending")
	}
	if m.IsStreamProcessAlive(id) {
		t.Fatal("SendIdleCompact must not spawn a process")
	}
}

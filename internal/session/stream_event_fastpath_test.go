package session

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStreamEventFastPath(t *testing.T) {
	tests := []struct {
		name          string
		line          string
		fastType      string
		wantType      string
		wantSubtype   string
		wantTransient bool
	}{
		{"stream_event", `{"type":"stream_event","event":{"type":"x"}}`, "stream_event", "stream_event", "", true},
		{"tool_progress", `{"type":"tool_progress","tool_use_id":"t"}`, "tool_progress", "tool_progress", "", true},
		{"user", `{"type":"user","message":{"content":"{\"type\":\"stream_event\"}"}}`, "user", "user", "", false},
		{"assistant", `{"type":"assistant","message":{}}`, "assistant", "assistant", "", false},
		{"longer type name", `{"type":"user_extra","subtype":"s"}`, "", "user_extra", "s", false},
		{"system keeps subtype", `{"type":"system","subtype":"thinking_tokens"}`, "", "system", "thinking_tokens", true},
		{"result keeps subtype", `{"type":"result","subtype":"success"}`, "", "result", "success", false},
		{"type not first", `{"uuid":"u","type":"stream_event"}`, "", "stream_event", "", true},
		{"spaces", `{"type": "stream_event"}`, "", "stream_event", "", true},
		{"cut off", `{"type":"user`, "", "", "", false},
		{"not json", `hello`, "", "", "", false},
		{"empty", ``, "", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := []byte(tt.line)
			assert.Equal(t, tt.fastType, leadingTypeOnlyEvent(line))
			ev := parseStreamEvent(line)
			assert.Equal(t, tt.wantType, ev.Type)
			assert.Equal(t, tt.wantSubtype, ev.Subtype)
			assert.Equal(t, tt.wantTransient, isTransientStreamLine(line))
		})
	}
}

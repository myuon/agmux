package session

import "testing"

func TestAssistantContextTokens(t *testing.T) {
	main := `{"type":"assistant","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":200,"cache_creation_input_tokens":30}}}`
	if n, ok := assistantContextTokens([]byte(main)); !ok || n != 240 {
		t.Fatalf("got %d %v, want 240 true", n, ok)
	}
	sub := `{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"usage":{"input_tokens":10}}}`
	if _, ok := assistantContextTokens([]byte(sub)); ok {
		t.Fatal("subagent line must be ignored")
	}
	boundary := `{"type":"system","subtype":"compact_boundary","compact_metadata":{"post_tokens":5}}`
	if _, ok := assistantContextTokens([]byte(boundary)); ok {
		t.Fatal("non-assistant line must be ignored")
	}
}

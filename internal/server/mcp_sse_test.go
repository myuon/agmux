package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsMCPToolCall(t *testing.T) {
	cases := map[string]bool{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`: true,
		`{"jsonrpc":"2.0","id":"a","method":"tools/call"}`:           true,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`:             false,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`:     false,
		`not json`: false,
	}
	for body, want := range cases {
		if got := isMCPToolCall([]byte(body)); got != want {
			t.Errorf("isMCPToolCall(%s) = %v, want %v", body, got, want)
		}
	}
}

func TestAcceptsEventStream(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/mcp/x", nil)
	if acceptsEventStream(r) {
		t.Error("no Accept header should not accept event stream")
	}
	r.Header.Set("Accept", "application/json, text/event-stream")
	if !acceptsEventStream(r) {
		t.Error("Streamable HTTP Accept header should accept event stream")
	}
}

func TestWriteMCPEventStream_HeadersFirstThenKeepAliveThenResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMCPEventStream(w, func() []byte {
			time.Sleep(300 * time.Millisecond)
			return []byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[]}}`)
		}, 50*time.Millisecond)
	}))
	defer srv.Close()

	start := time.Now()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// Headers must arrive before the handler finishes.
	if elapsed := time.Since(start); elapsed >= 300*time.Millisecond {
		t.Fatalf("headers arrived after %v, want before the handler returns", elapsed)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}

	buf := new(strings.Builder)
	b := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(b)
		buf.Write(b[:n])
		if err != nil {
			break
		}
	}
	out := buf.String()
	if !strings.Contains(out, ": keep-alive\n\n") {
		t.Errorf("missing keep-alive comment in %q", out)
	}
	want := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[]}}\n\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("body = %q, want suffix %q", out, want)
	}
}

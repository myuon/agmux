package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// mcpKeepAliveInterval is how often an SSE comment is sent while a tool call
// is still running.
const mcpKeepAliveInterval = 15 * time.Second

// acceptsEventStream reports whether the MCP client accepts an SSE response
// (Streamable HTTP clients send "application/json, text/event-stream").
func acceptsEventStream(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/event-stream")
}

// isMCPToolCall reports whether body is a JSON-RPC tools/call request.
func isMCPToolCall(body []byte) bool {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return false
	}
	return len(req.ID) > 0 && req.Method == "tools/call"
}

// writeMCPEventStream sends the response headers immediately, runs handle,
// writes an SSE comment every interval until it returns, and then sends its
// result as a single "message" event.
func writeMCPEventStream(w http.ResponseWriter, handle func() []byte, interval time.Duration) {
	flusher, _ := w.(http.Flusher)
	flush := func() {
		if flusher != nil {
			flusher.Flush()
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flush()

	done := make(chan []byte, 1)
	go func() { done <- handle() }()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	writeFailed := false
	for {
		select {
		case <-ticker.C:
			if writeFailed {
				continue
			}
			if _, err := w.Write([]byte(": keep-alive\n\n")); err != nil {
				writeFailed = true
				continue
			}
			flush()
		case respBody := <-done:
			if respBody == nil || writeFailed {
				return
			}
			var buf bytes.Buffer
			buf.WriteString("event: message\n")
			for _, line := range bytes.Split(respBody, []byte("\n")) {
				buf.WriteString("data: ")
				buf.Write(line)
				buf.WriteString("\n")
			}
			buf.WriteString("\n")
			if _, err := w.Write(buf.Bytes()); err != nil {
				slog.Error("failed to write MCP SSE response", "error", err)
				return
			}
			flush()
			return
		}
	}
}

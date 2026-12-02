package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/myuon/agmux/internal/session"
)

// streamSessions is a SessionService stub serving fixed stream lines per
// session.
type streamSessions struct {
	session.SessionService
	lines map[string][]string
}

func (s *streamSessions) get(id string) ([]string, error) {
	l, ok := s.lines[id]
	if !ok {
		return nil, errors.New("session not found")
	}
	return l, nil
}

func (s *streamSessions) GetStreamLines(id string, limit int) ([]string, int, error) {
	l, err := s.get(id)
	if err != nil {
		return nil, 0, err
	}
	total := len(l)
	if limit > 0 && len(l) > limit {
		l = l[len(l)-limit:]
	}
	return l, total, nil
}

func (s *streamSessions) GetStreamLinesAfter(id string, after int) ([]string, int, error) {
	l, err := s.get(id)
	if err != nil {
		return nil, 0, err
	}
	if after > len(l) {
		after = len(l)
	}
	return l[after:], len(l), nil
}

func (s *streamSessions) GetStreamLinesBefore(id string, before, limit int) ([]string, int, int, error) {
	l, err := s.get(id)
	if err != nil {
		return nil, 0, 0, err
	}
	page, start := session.PageLinesBefore(l, before, limit)
	return page, start, len(l), nil
}

func (s *streamSessions) AnnotateSubagentOwnedTaskLines(id string, lines []string) []string {
	return lines
}

var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\nfake-png-body")
	jpegBytes = []byte("\xff\xd8\xff\xe0fake-jpeg-body")
	pngB64    = base64.StdEncoding.EncodeToString(pngBytes)
	jpegB64   = base64.StdEncoding.EncodeToString(jpegBytes)
)

func toolResultImageLine(b64, mediaType string) string {
	return `{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_1","type":"tool_result","content":[{"type":"text","text":"shot <ok> & done"},{"type":"image","source":{"type":"base64","media_type":"` + mediaType + `","data":"` + b64 + `"}}]}]},"parent_tool_use_id":null,"tool_use_result":{"type":"image","file":{"base64":"` + b64 + `","type":"` + mediaType + `","originalSize":123456789012}}}`
}

func newStreamImageTestServer(t *testing.T, lines map[string][]string) *Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &Server{logger: logger, hub: NewHub(logger), sessions: &streamSessions{lines: lines}, startTime: time.Now()}
	s.setupRoutes()
	return s
}

func doGet(s *Server, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "localhost:4321"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestRewriteStreamLineImages(t *testing.T) {
	line := toolResultImageLine(pngB64, "image/png")
	var got []string
	out := rewriteStreamLineImages("sess1", 7, line, func(key, mt, data string) {
		got = append(got, key+" "+mt)
		if data != pngB64 {
			t.Errorf("onImage data = %q", data)
		}
	})
	if strings.Contains(out, pngB64) {
		t.Fatalf("base64 payload still in rewritten line: %s", out)
	}
	wantKey := streamImageKey(7, pngB64)
	if len(got) != 2 || got[0] != wantKey+" image/png" || got[1] != wantKey+" image/png" {
		t.Fatalf("onImage calls = %v, want two calls for %s", got, wantKey)
	}

	var v struct {
		Message struct {
			Content []struct {
				Content []struct {
					Type   string            `json:"type"`
					Text   string            `json:"text"`
					Source map[string]string `json:"source"`
				} `json:"content"`
			} `json:"content"`
		} `json:"message"`
		ToolUseResult struct {
			File map[string]json.RawMessage `json:"file"`
		} `json:"tool_use_result"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("rewritten line is not JSON: %v", err)
	}
	blocks := v.Message.Content[0].Content
	if blocks[0].Type != "text" || blocks[0].Text != "shot <ok> & done" {
		t.Errorf("text block changed: %+v", blocks[0])
	}
	src := blocks[1].Source
	wantURL := "/api/sessions/sess1/stream/image/" + wantKey
	if src["type"] != streamImageRefType || src["media_type"] != "image/png" || src["url"] != wantURL || src["data"] != "" {
		t.Errorf("image source = %v", src)
	}
	file := v.ToolUseResult.File
	if _, ok := file["base64"]; ok {
		t.Errorf("tool_use_result.file.base64 kept")
	}
	if string(file[streamImageRefURLField]) != `"`+wantURL+`"` {
		t.Errorf("tool_use_result.file url = %s", file[streamImageRefURLField])
	}
	// Large integers must survive the round trip unchanged.
	if string(file["originalSize"]) != "123456789012" {
		t.Errorf("originalSize = %s", file["originalSize"])
	}
	if !strings.Contains(out, "shot <ok> & done") {
		t.Errorf("HTML characters were escaped: %s", out)
	}

	// The key resolves back to the same bytes from the original line.
	idx, hash, ok := parseStreamImageKey(wantKey)
	if !ok || idx != 7 {
		t.Fatalf("parse key %q = %d %v", wantKey, idx, ok)
	}
	mt, data, ok := findStreamImage(line, hash)
	if !ok || mt != "image/png" || data != pngB64 {
		t.Fatalf("findStreamImage = %q %v", mt, ok)
	}
}

func TestRewriteStreamLineImagesLeavesOtherLinesAlone(t *testing.T) {
	for _, line := range []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`,
		`{"type":"user","message":{"role":"user","content":"mentions \"base64\" in text"}}`,
		`{"type":"user","message":{"content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0="}}]}}`,
		`not json "base64"`,
	} {
		if out := rewriteStreamLineImages("s", 0, line, nil); out != line {
			t.Errorf("line changed:\n in: %s\nout: %s", line, out)
		}
	}
}

func TestSessionStreamRewritesImages(t *testing.T) {
	lines := []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"a"}]}}`,
		toolResultImageLine(pngB64, "image/png"),
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"look"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"` + jpegB64 + `"}}]}}`,
	}
	s := newStreamImageTestServer(t, map[string][]string{"s1": lines})

	for _, path := range []string{
		"/api/sessions/s1/stream?limit=50",
		"/api/sessions/s1/stream?before=3&limit=50",
		"/api/sessions/s1/stream?after=0",
	} {
		rec := doGet(s, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, pngB64) || strings.Contains(body, jpegB64) {
			t.Errorf("%s still has inline base64", path)
		}
		if !strings.Contains(body, "/api/sessions/s1/stream/image/"+streamImageKey(1, pngB64)) ||
			!strings.Contains(body, "/api/sessions/s1/stream/image/"+streamImageKey(2, jpegB64)) {
			t.Errorf("%s missing image refs: %s", path, body)
		}
	}

	// A page that starts mid-stream keys lines by their absolute index.
	rec := doGet(s, "/api/sessions/s1/stream?after=2")
	if !strings.Contains(rec.Body.String(), streamImageKey(2, jpegB64)) {
		t.Errorf("after=2 key not absolute: %s", rec.Body.String())
	}
}

func TestSubagentStreamRewritesImages(t *testing.T) {
	sub := `{"type":"user","parent_tool_use_id":"toolu_agent","message":{"role":"user","content":[{"tool_use_id":"toolu_x","type":"tool_result","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + pngB64 + `"}}]}]}}`
	lines := []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"a"}]}}`,
		toolResultImageLine(jpegB64, "image/jpeg"),
		sub,
	}
	s := newStreamImageTestServer(t, map[string][]string{"s1": lines})
	rec := doGet(s, "/api/sessions/s1/stream/subagent?parentToolUseId=toolu_agent")
	if rec.Code != http.StatusOK {
		t.Fatalf("subagent = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, pngB64) || !strings.Contains(body, streamImageKey(2, pngB64)) {
		t.Errorf("subagent body not rewritten with absolute index: %s", body)
	}
}

func TestGetStreamImage(t *testing.T) {
	lines := []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"a"}]}}`,
		toolResultImageLine(pngB64, "image/png"),
		`{"type":"user","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"` + jpegB64 + `"}}]}}`,
	}
	other := []string{toolResultImageLine(jpegB64, "image/jpeg")}

	check := func(t *testing.T, s *Server) {
		t.Helper()
		for _, c := range []struct {
			key  string
			body []byte
			ct   string
		}{
			{streamImageKey(1, pngB64), pngBytes, "image/png"},
			{streamImageKey(2, jpegB64), jpegBytes, "image/jpeg"},
		} {
			rec := doGet(s, "/api/sessions/s1/stream/image/"+c.key)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s = %d %s", c.key, rec.Code, rec.Body.String())
			}
			if !bytes.Equal(rec.Body.Bytes(), c.body) {
				t.Errorf("%s body = %q", c.key, rec.Body.Bytes())
			}
			if got := rec.Header().Get("Content-Type"); got != c.ct {
				t.Errorf("%s content type = %q, want %q", c.key, got, c.ct)
			}
			if got := rec.Header().Get("Cache-Control"); got != "private, max-age=31536000, immutable" {
				t.Errorf("cache-control = %q", got)
			}
		}

		for _, path := range []string{
			// Bad keys.
			"/api/sessions/s1/stream/image/nope",
			"/api/sessions/s1/stream/image/1-" + strings.Repeat("g", 32),
			"/api/sessions/s1/stream/image/..%2F..%2Fetc%2Fpasswd",
			"/api/sessions/s1/stream/image/-1-" + streamImageHash(pngB64),
			// Hash mismatch: right line, wrong image / wrong line, right image.
			"/api/sessions/s1/stream/image/1-" + streamImageHash(jpegB64),
			"/api/sessions/s1/stream/image/0-" + streamImageHash(pngB64),
			"/api/sessions/s1/stream/image/99-" + streamImageHash(pngB64),
			// Another session's image is not reachable through s1, and s1's
			// image is not reachable through s2 or an unknown session.
			"/api/sessions/s1/stream/image/0-" + streamImageHash(jpegB64),
			"/api/sessions/s2/stream/image/" + streamImageKey(1, pngB64),
			"/api/sessions/nope/stream/image/" + streamImageKey(1, pngB64),
		} {
			if rec := doGet(s, path); rec.Code != http.StatusNotFound {
				t.Errorf("%s = %d, want 404", path, rec.Code)
			}
		}
	}

	t.Run("from stream", func(t *testing.T) {
		check(t, newStreamImageTestServer(t, map[string][]string{"s1": lines, "s2": other}))
	})
	t.Run("from cache after rewrite", func(t *testing.T) {
		s := newStreamImageTestServer(t, map[string][]string{"s1": lines, "s2": other})
		if rec := doGet(s, "/api/sessions/s1/stream?limit=50"); rec.Code != http.StatusOK {
			t.Fatal(rec.Code)
		}
		if rec := doGet(s, "/api/sessions/s2/stream?limit=50"); rec.Code != http.StatusOK {
			t.Fatal(rec.Code)
		}
		// Drop the stream so only the cache can answer.
		s.sessions.(*streamSessions).lines = map[string][]string{}
		check(t, s)
	})
}

func TestStreamImageCacheEvicts(t *testing.T) {
	c := streamImageCache{max: 10}
	c.put("a", "image/png", "12345")
	c.put("b", "image/png", "12345")
	c.get("a") // a is now the most recent
	c.put("c", "image/png", "12345")
	if _, _, ok := c.get("b"); ok {
		t.Error("b should have been evicted")
	}
	if _, _, ok := c.get("a"); !ok {
		t.Error("a should remain")
	}
	c.put("huge", "image/png", strings.Repeat("x", 11))
	if _, _, ok := c.get("huge"); ok {
		t.Error("entries larger than the cache must not be stored")
	}
}

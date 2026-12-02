package server

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
)

// Stream lines can carry screenshots as inline base64 (tool_result content,
// user messages, tool_use_result.file). They dominate the size of the stream
// API responses and barely compress, so the HTTP/WebSocket stream responses
// replace each one with a URL that serves the decoded bytes on demand. The
// stream file itself is never modified: search, learning, the CLI and
// fork/copy keep reading the raw lines.
//
// Image key: "<lineIndex>-<hash>", where lineIndex is the line's position in
// the session's (post-clear, normalized) stream and hash is the first 128 bits
// of sha256 over the base64 payload, hex encoded. The lookup reads only that
// line and returns the image in it whose payload hashes to the same value;
// anything else is a 404.

// streamImageRefType is the source.type of an image block whose payload was
// replaced by a URL.
const streamImageRefType = "agmux_ref"

// streamImageRefURLField replaces "base64" in tool_use_result.file objects.
const streamImageRefURLField = "agmux_ref_url"

var streamImageKeyRe = regexp.MustCompile(`^([0-9]{1,9})-([0-9a-f]{32})$`)

func streamImageHash(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:16])
}

func streamImageKey(lineIdx int, data string) string {
	return strconv.Itoa(lineIdx) + "-" + streamImageHash(data)
}

func parseStreamImageKey(key string) (int, string, bool) {
	m := streamImageKeyRe.FindStringSubmatch(key)
	if m == nil {
		return 0, "", false
	}
	idx, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, "", false
	}
	return idx, m[2], true
}

func streamImageURL(sessionID, key string) string {
	return "/api/sessions/" + url.PathEscape(sessionID) + "/stream/image/" + key
}

// streamImage is an inline image found in a decoded stream line.
type streamImage struct {
	obj       map[string]interface{} // object holding the payload
	isFile    bool                   // tool_use_result.file shape ({type:"image/png", base64})
	mediaType string
	data      string
}

// walkStreamImages calls fn for every inline base64 image in v:
//   - {type:"image", source:{type:"base64", media_type, data}} (message content,
//     tool_result content, tool_use_result.content)
//   - {type:"image/<x>", base64} (tool_use_result.file of the Read tool)
func walkStreamImages(v interface{}, fn func(streamImage)) {
	switch t := v.(type) {
	case map[string]interface{}:
		if typ, _ := t["type"].(string); typ == "image" {
			if src, ok := t["source"].(map[string]interface{}); ok {
				if st, _ := src["type"].(string); st == "base64" {
					if data, _ := src["data"].(string); data != "" {
						mt, _ := src["media_type"].(string)
						fn(streamImage{obj: t, mediaType: mt, data: data})
					}
				}
			}
		} else if strings.HasPrefix(typ, "image/") {
			if data, _ := t["base64"].(string); data != "" {
				fn(streamImage{obj: t, isFile: true, mediaType: typ, data: data})
			}
		}
		for _, child := range t {
			walkStreamImages(child, fn)
		}
	case []interface{}:
		for _, child := range t {
			walkStreamImages(child, fn)
		}
	}
}

func decodeStreamLine(line string) (interface{}, bool) {
	// Every image shape contains the literal "base64" (source.type or the
	// file field name); skip decoding the vast majority of lines.
	if !strings.Contains(line, `"base64"`) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber() // keep numbers byte-identical
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return v, true
}

// rewriteStreamLineImages replaces the inline images of the line at lineIdx
// with references to the image endpoint. onImage (may be nil) receives each
// replaced image with its key. Lines without images are returned unchanged.
func rewriteStreamLineImages(sessionID string, lineIdx int, line string, onImage func(key, mediaType, data string)) string {
	v, ok := decodeStreamLine(line)
	if !ok {
		return line
	}
	changed := false
	walkStreamImages(v, func(img streamImage) {
		key := streamImageKey(lineIdx, img.data)
		u := streamImageURL(sessionID, key)
		if img.isFile {
			delete(img.obj, "base64")
			img.obj[streamImageRefURLField] = u
		} else {
			img.obj["source"] = map[string]interface{}{
				"type":       streamImageRefType,
				"media_type": img.mediaType,
				"url":        u,
			}
		}
		if onImage != nil {
			onImage(key, img.mediaType, img.data)
		}
		changed = true
	})
	if !changed {
		return line
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return line
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// findStreamImage returns the image in line whose payload hashes to hash.
func findStreamImage(line, hash string) (mediaType, data string, ok bool) {
	v, decoded := decodeStreamLine(line)
	if !decoded {
		return "", "", false
	}
	walkStreamImages(v, func(img streamImage) {
		if !ok && streamImageHash(img.data) == hash {
			mediaType, data, ok = img.mediaType, img.data, true
		}
	})
	return mediaType, data, ok
}

// rewriteStreamLines rewrites lines[i] as the line at index start+i and
// returns them as raw JSON for the response.
func (s *Server) rewriteStreamLines(sessionID string, start int, lines []string) []json.RawMessage {
	result := make([]json.RawMessage, 0, len(lines))
	for i, line := range lines {
		result = append(result, json.RawMessage(s.rewriteStreamLine(sessionID, start+i, line)))
	}
	return result
}

func (s *Server) rewriteStreamLine(sessionID string, lineIdx int, line string) string {
	return rewriteStreamLineImages(sessionID, lineIdx, line, func(key, mediaType, data string) {
		s.streamImages.put(sessionID+"/"+key, mediaType, data)
	})
}

// getStreamImage serves an image referenced by a rewritten stream line.
func (s *Server) getStreamImage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	key := chi.URLParam(r, "key")
	idx, hash, ok := parseStreamImageKey(key)
	if !ok {
		writeError(w, http.StatusNotFound, "image not found")
		return
	}

	// The browser asks for the image right after receiving the rewritten
	// lines, so the cache normally answers without touching the stream (for
	// an exited session, reading a line means reading the whole file).
	mediaType, data, ok := s.streamImages.get(id + "/" + key)
	if !ok {
		lines, start, _, err := s.sessions.GetStreamLinesBefore(id, idx+1, 1)
		if err != nil || len(lines) != 1 || start != idx {
			writeError(w, http.StatusNotFound, "image not found")
			return
		}
		mediaType, data, ok = findStreamImage(lines[0], hash)
		if !ok {
			writeError(w, http.StatusNotFound, "image not found")
			return
		}
		s.streamImages.put(id+"/"+key, mediaType, data)
	}

	body, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid image data")
		return
	}
	if !strings.HasPrefix(mediaType, "image/") {
		mediaType = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", mediaType)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("X-Content-Type-Options", "nosniff")
	// The bytes come from tool output; never let them run as a document
	// (e.g. an SVG opened directly).
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// streamImageCacheMaxBytes bounds the base64 payloads kept by streamImageCache.
const streamImageCacheMaxBytes = 64 << 20

// streamImageCache is a size-bounded LRU of images handed out by the stream
// responses, keyed by "<sessionID>/<key>". The zero value is ready to use.
type streamImageCache struct {
	mu      sync.Mutex
	order   *list.List // front = most recent; values are *streamImageEntry
	entries map[string]*list.Element
	size    int
	max     int // 0 means streamImageCacheMaxBytes
}

type streamImageEntry struct {
	key, mediaType, data string
}

func (c *streamImageCache) put(key, mediaType, data string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*list.Element{}
		c.order = list.New()
	}
	limit := c.max
	if limit == 0 {
		limit = streamImageCacheMaxBytes
	}
	if len(data) > limit {
		return
	}
	if el, ok := c.entries[key]; ok {
		c.order.MoveToFront(el)
		return
	}
	c.entries[key] = c.order.PushFront(&streamImageEntry{key: key, mediaType: mediaType, data: data})
	c.size += len(data)
	for c.size > limit {
		el := c.order.Back()
		e := el.Value.(*streamImageEntry)
		c.order.Remove(el)
		delete(c.entries, e.key)
		c.size -= len(e.data)
	}
}

func (c *streamImageCache) get(key string) (string, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return "", "", false
	}
	c.order.MoveToFront(el)
	e := el.Value.(*streamImageEntry)
	return e.mediaType, e.data, true
}

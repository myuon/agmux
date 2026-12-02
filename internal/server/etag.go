package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

// weakETag returns a weak ETag built from the hash of the given parts. It is
// weak because the Compress middleware may change the encoded bytes while the
// representation stays the same.
func weakETag(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write(p)
		_, _ = h.Write([]byte{0})
	}
	return `W/"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

// etagMatches reports whether the If-None-Match header matches etag, using the
// weak comparison required for If-None-Match (RFC 9110 13.1.2).
func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	want := strings.TrimPrefix(etag, "W/")
	for _, c := range strings.Split(ifNoneMatch, ",") {
		c = strings.TrimSpace(c)
		if c == "*" || strings.TrimPrefix(c, "W/") == want {
			return true
		}
	}
	return false
}

// writeCachedBody sends body with the given ETag and
// "Cache-Control: private, no-cache" (the client may store it but must
// revalidate every time). If the request's If-None-Match matches, it replies
// 304 without a body. Other headers (Content-Type, CSP, ...) must already be
// set on w.
func writeCachedBody(w http.ResponseWriter, r *http.Request, etag string, body []byte) {
	h := w.Header()
	h.Set("ETag", etag)
	h.Set("Cache-Control", "private, no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		h.Del("Content-Length")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

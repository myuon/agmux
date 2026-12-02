package server

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newDiffTestServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	repo := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	run("init", "-q")
	run("config", "user.email", "t@example.com")
	run("config", "user.name", "t")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644))
	run("add", ".")
	run("commit", "-q", "-m", "init")

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &Server{logger: logger, sessions: projectSessions{projects: map[string]string{"s1": repo}}}
	r := chi.NewRouter()
	r.Get("/api/sessions/{id}/diff", s.getSessionDiff)
	return r, repo
}

func getDiff(h http.Handler, path, ifNoneMatch string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestSessionDiffETag304(t *testing.T) {
	h, repo := newDiffTestServer(t)
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("two\n"), 0o644))

	first := getDiff(h, "/api/sessions/s1/diff", "")
	require.Equal(t, 200, first.Code, first.Body.String())
	assert.Equal(t, "private, no-cache", first.Header().Get("Cache-Control"))
	assert.Equal(t, "application/json", first.Header().Get("Content-Type"))
	etag := first.Header().Get("ETag")
	require.NotEmpty(t, etag)
	var body struct {
		Files []diffFileEntry `json:"files"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &body))
	require.Len(t, body.Files, 1)
	assert.Equal(t, "a.txt", body.Files[0].Path)
	assert.Equal(t, "M", body.Files[0].Status)
	assert.Contains(t, body.Files[0].Diff, "+two")

	// Unchanged → 304 with no body.
	nm := getDiff(h, "/api/sessions/s1/diff", etag)
	assert.Equal(t, http.StatusNotModified, nm.Code)
	assert.Empty(t, nm.Body.String())
	assert.Equal(t, etag, nm.Header().Get("ETag"))

	// The file is still "M" in git status but its content changed: the old
	// ETag must not match.
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("three\n"), 0o644))
	changed := getDiff(h, "/api/sessions/s1/diff", etag)
	require.Equal(t, 200, changed.Code)
	assert.Contains(t, changed.Body.String(), "+three")
	assert.NotEqual(t, etag, changed.Header().Get("ETag"))
}

func TestSessionDiffSummary(t *testing.T) {
	h, repo := newDiffTestServer(t)
	require.NoError(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte("two\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "new.txt"), []byte("new\n"), 0o644))

	w := getDiff(h, "/api/sessions/s1/diff?summary=1", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	var body struct {
		Files []diffFileEntry `json:"files"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Files, 2)
	assert.Equal(t, diffFileEntry{Path: "a.txt", Status: "M"}, body.Files[0])
	assert.Equal(t, diffFileEntry{Path: "new.txt", Status: "?"}, body.Files[1])

	nm := getDiff(h, "/api/sessions/s1/diff?summary=1", w.Header().Get("ETag"))
	assert.Equal(t, http.StatusNotModified, nm.Code)
}

func TestSessionDiffSummaryClean(t *testing.T) {
	h, _ := newDiffTestServer(t)
	w := getDiff(h, "/api/sessions/s1/diff?summary=1", "")
	require.Equal(t, 200, w.Code)
	assert.JSONEq(t, `{"files":[]}`, w.Body.String())
}

func TestETagMatches(t *testing.T) {
	assert.True(t, etagMatches(`W/"abc"`, `W/"abc"`))
	assert.True(t, etagMatches(`"abc"`, `W/"abc"`))
	assert.True(t, etagMatches(`"x", W/"abc"`, `W/"abc"`))
	assert.True(t, etagMatches(`*`, `W/"abc"`))
	assert.False(t, etagMatches(``, `W/"abc"`))
	assert.False(t, etagMatches(`W/"abd"`, `W/"abc"`))
}

func TestSessionDiffNonGitProject(t *testing.T) {
	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &Server{logger: logger, sessions: projectSessions{projects: map[string]string{"s1": dir}}}
	r := chi.NewRouter()
	r.Get("/api/sessions/{id}/diff", s.getSessionDiff)
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))

	for _, path := range []string{"/api/sessions/s1/diff", "/api/sessions/s1/diff?summary=1"} {
		w := getDiff(r, path, "")
		require.Equal(t, 200, w.Code, w.Body.String())
		assert.JSONEq(t, `{"files":[]}`, w.Body.String(), path)
	}
}

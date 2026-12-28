// Package claudebridge holds the Claude CLI mod of the experimental
// claude_bridge feature (#1016) and the helpers to install it and to
// authenticate what it sends.
//
// The mod is embedded in the binary and written out under ~/.agmux while the
// feature is on. agmux points CLAUDE_CODE_PLUGIN_DIRS at it when starting a
// claude process; the mod then POSTs session.start / turn.start /
// turn.complete with the live context size to AGMUX_BRIDGE_URL, carrying
// AGMUX_BRIDGE_TOKEN in the TokenHeader header.
package claudebridge

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// FeatureName is the experimental flag name.
const FeatureName = "claude_bridge"

// Environment variables set on the claude process.
const (
	EnvPluginDirs = "CLAUDE_CODE_PLUGIN_DIRS"
	EnvURL        = "AGMUX_BRIDGE_URL"
	EnvToken      = "AGMUX_BRIDGE_TOKEN"
)

// TokenHeader carries the per-session token on the mod's requests.
const TokenHeader = "X-Agmux-Bridge-Token"

// PluginDirsSeparator joins entries of CLAUDE_CODE_PLUGIN_DIRS. Checked with
// Claude Code 2.1.337: "a:b" loads both mods, "a,b" loads neither, and a
// missing folder in the list is skipped.
const PluginDirsSeparator = string(os.PathListSeparator)

//go:embed all:mod
var modFS embed.FS

// BaseDir returns ~/.agmux/claude-bridge under agmuxDir.
func BaseDir(agmuxDir string) string {
	return filepath.Join(agmuxDir, "claude-bridge")
}

// ModDir is the folder the mod is written to.
func ModDir(agmuxDir string) string {
	return filepath.Join(BaseDir(agmuxDir), "mod")
}

var writeMu sync.Mutex

// EnsureMod writes the embedded mod to dir, rewriting only files whose
// content differs. Files the CLI adds there (e.g. .claude-plugin/types) are
// left alone.
func EnsureMod(dir string) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	return fs.WalkDir(modFS, "mod", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, "mod"), "/")
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		want, err := modFS.ReadFile(p)
		if err != nil {
			return err
		}
		if have, err := os.ReadFile(target); err == nil && bytes.Equal(have, want) {
			return nil
		}
		tmp := target + ".tmp"
		if err := os.WriteFile(tmp, want, 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, target)
	})
}

// LoadOrCreateSecret returns the HMAC key stored at path, creating a random
// one (0600) on first use. It is persisted so tokens given to claude processes
// stay valid across daemon restarts (holders outlive the daemon).
func LoadOrCreateSecret(path string) ([]byte, error) {
	writeMu.Lock()
	defer writeMu.Unlock()
	if b, err := os.ReadFile(path); err == nil {
		key, derr := hex.DecodeString(strings.TrimSpace(string(b)))
		if derr == nil && len(key) >= 32 {
			return key, nil
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate bridge secret: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// Token is the per-session token: HMAC-SHA256(secret, sessionID) in hex.
func Token(secret []byte, sessionID string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(sessionID))
	return hex.EncodeToString(m.Sum(nil))
}

// ValidToken reports whether token is the token of sessionID.
func ValidToken(secret []byte, sessionID, token string) bool {
	if len(secret) == 0 || sessionID == "" || token == "" {
		return false
	}
	return hmac.Equal([]byte(Token(secret, sessionID)), []byte(token))
}

// MergePluginDirs appends dir to an existing CLAUDE_CODE_PLUGIN_DIRS value,
// keeping the existing entries and not adding dir twice.
func MergePluginDirs(existing, dir string) string {
	if existing == "" {
		return dir
	}
	for _, e := range strings.Split(existing, PluginDirsSeparator) {
		if filepath.Clean(e) == filepath.Clean(dir) {
			return existing
		}
	}
	return existing + PluginDirsSeparator + dir
}

// EventURL is the endpoint the mod of sessionID posts to.
func EventURL(port int, sessionID string) string {
	return fmt.Sprintf("http://127.0.0.1:%d/api/claude-bridge/sessions/%s/events", port, url.PathEscape(sessionID))
}

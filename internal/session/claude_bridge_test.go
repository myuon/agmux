package session

import (
	"os"
	"strings"
	"testing"
)

func envValue(env []string, key string) (string, int) {
	val, n := "", 0
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == key {
			val = v
			n++
		}
	}
	return val, n
}

// unsetEnv removes key from the process environment for the duration of the
// test. t.Setenv alone would leave "KEY=" behind, and tests run inside an
// agmux-managed session inherit AGMUX_BRIDGE_* from the parent.
func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "") // registers restore of the original value
	os.Unsetenv(key)
}

func TestClaudeBridgeEnv_NoSourceOrOffLeavesEnv(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", "/inherited")
	unsetEnv(t, "AGMUX_BRIDGE_URL")
	unsetEnv(t, "AGMUX_BRIDGE_TOKEN")
	SetClaudeBridgeEnvSource(nil)
	cmd := NewClaudeProvider("", "").BuildStreamCommand(StreamOpts{SessionID: "s1", ProjectPath: "/tmp"})
	if v, _ := envValue(cmd.Env, "CLAUDE_CODE_PLUGIN_DIRS"); v != "/inherited" {
		t.Fatalf("CLAUDE_CODE_PLUGIN_DIRS = %q", v)
	}
	if _, n := envValue(cmd.Env, "AGMUX_BRIDGE_URL"); n != 0 {
		t.Fatal("AGMUX_BRIDGE_URL set without a source")
	}

	// A source that reports the feature off (empty dir) changes nothing.
	SetClaudeBridgeEnvSource(func(string) (string, map[string]string) { return "", nil })
	t.Cleanup(func() { SetClaudeBridgeEnvSource(nil) })
	cmd = NewClaudeProvider("", "").BuildStreamCommand(StreamOpts{SessionID: "s1", ProjectPath: "/tmp"})
	if v, _ := envValue(cmd.Env, "CLAUDE_CODE_PLUGIN_DIRS"); v != "/inherited" {
		t.Fatalf("CLAUDE_CODE_PLUGIN_DIRS = %q", v)
	}
	if _, n := envValue(cmd.Env, "AGMUX_BRIDGE_TOKEN"); n != 0 {
		t.Fatal("AGMUX_BRIDGE_TOKEN set while off")
	}
}

func TestClaudeBridgeEnv_AppendsModDir(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", "/inherited")
	t.Setenv("AGMUX_BRIDGE_URL", "http://stale")
	var gotID string
	SetClaudeBridgeEnvSource(func(id string) (string, map[string]string) {
		gotID = id
		return "/home/.agmux/claude-bridge/mod", map[string]string{
			"AGMUX_BRIDGE_URL":   "http://127.0.0.1:4321/api/claude-bridge/sessions/" + id + "/events",
			"AGMUX_BRIDGE_TOKEN": "tok",
		}
	})
	t.Cleanup(func() { SetClaudeBridgeEnvSource(nil) })

	cmd := NewClaudeProvider("", "").BuildStreamCommand(StreamOpts{SessionID: "s1", ProjectPath: "/tmp"})
	if gotID != "s1" {
		t.Fatalf("source called with %q", gotID)
	}
	if v, n := envValue(cmd.Env, "CLAUDE_CODE_PLUGIN_DIRS"); v != "/inherited:/home/.agmux/claude-bridge/mod" || n != 1 {
		t.Fatalf("CLAUDE_CODE_PLUGIN_DIRS = %q (x%d)", v, n)
	}
	if v, n := envValue(cmd.Env, "AGMUX_BRIDGE_URL"); v != "http://127.0.0.1:4321/api/claude-bridge/sessions/s1/events" || n != 1 {
		t.Fatalf("AGMUX_BRIDGE_URL = %q (x%d)", v, n)
	}
	if v, _ := envValue(cmd.Env, "AGMUX_BRIDGE_TOKEN"); v != "tok" {
		t.Fatalf("AGMUX_BRIDGE_TOKEN = %q", v)
	}
}

func TestClaudeBridgeEnv_NoInheritedPluginDirs(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", "")
	SetClaudeBridgeEnvSource(func(string) (string, map[string]string) { return "/mod", nil })
	t.Cleanup(func() { SetClaudeBridgeEnvSource(nil) })
	env := appendClaudeBridgeEnv([]string{"PATH=/bin"}, "s1")
	if v, _ := envValue(env, "CLAUDE_CODE_PLUGIN_DIRS"); v != "/mod" {
		t.Fatalf("CLAUDE_CODE_PLUGIN_DIRS = %q", v)
	}
}

func TestClaudeBridgeEnv_NotForCodex(t *testing.T) {
	called := false
	SetClaudeBridgeEnvSource(func(string) (string, map[string]string) { called = true; return "/mod", nil })
	t.Cleanup(func() { SetClaudeBridgeEnvSource(nil) })
	NewCodexProvider("codex").BuildStreamCommand(StreamOpts{SessionID: "s1", ProjectPath: "/tmp"})
	if called {
		t.Fatal("claude_bridge env applied to codex")
	}
}

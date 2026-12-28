package claudebridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMergePluginDirs(t *testing.T) {
	cases := []struct{ existing, dir, want string }{
		{"", "/m", "/m"},
		{"/a", "/m", "/a:/m"},
		{"/a:/b", "/m", "/a:/b:/m"},
		{"/a:/m", "/m", "/a:/m"},
		{"/a:/m/", "/m", "/a:/m/"},
	}
	for _, c := range cases {
		if got := MergePluginDirs(c.existing, c.dir); got != c.want {
			t.Errorf("MergePluginDirs(%q, %q) = %q, want %q", c.existing, c.dir, got, c.want)
		}
	}
}

func TestToken(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	tok := Token(secret, "s1")
	if !ValidToken(secret, "s1", tok) {
		t.Fatal("own token rejected")
	}
	if ValidToken(secret, "s2", tok) {
		t.Fatal("token of another session accepted")
	}
	if ValidToken(secret, "s1", "") || ValidToken(nil, "s1", tok) {
		t.Fatal("empty token or secret accepted")
	}
	if ValidToken([]byte("another-secret-another-secret-xx"), "s1", tok) {
		t.Fatal("token under another secret accepted")
	}
}

func TestLoadOrCreateSecretPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cb", "secret")
	a, err := LoadOrCreateSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateSecret(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(a) != string(b) || len(a) != 32 {
		t.Fatalf("secret not persisted: %x vs %x", a, b)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("secret mode = %v", st.Mode().Perm())
	}
}

func TestEnsureMod(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "mod")
	if err := EnsureMod(dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".claude-plugin/plugin.json", "hooks/hooks.json", "hooks/register.ts"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s not written: %v", f, err)
		}
	}
	// A changed file is restored; files the CLI adds are kept.
	reg := filepath.Join(dir, "hooks", "register.ts")
	if err := os.WriteFile(reg, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(dir, ".claude-plugin", "types", "x.d.ts")
	if err := os.MkdirAll(filepath.Dir(extra), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extra, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureMod(dir); err != nil {
		t.Fatal(err)
	}
	want, _ := modFS.ReadFile("mod/hooks/register.ts")
	got, _ := os.ReadFile(reg)
	if string(got) != string(want) {
		t.Fatal("register.ts not restored")
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatal("file added by the CLI was removed")
	}
}

func TestEventURL(t *testing.T) {
	if got := EventURL(4321, "abc_D-1"); got != "http://127.0.0.1:4321/api/claude-bridge/sessions/abc_D-1/events" {
		t.Fatal(got)
	}
}

package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type RoleTemplate struct {
	Name         string `toml:"name" json:"name"`
	Provider     string `toml:"provider" json:"provider"`
	Model        string `toml:"model,omitempty" json:"model,omitempty"`
	SystemPrompt string `toml:"systemPrompt" json:"systemPrompt"`
}

type PromptTemplate struct {
	Name     string `toml:"name" json:"name"`
	Prompt   string `toml:"prompt" json:"prompt"`
	Category string `toml:"category" json:"category"`
}

type Config struct {
	Server          ServerConfig        `toml:"server"`
	Daemon          DaemonConfig        `toml:"daemon"`
	Session         SessionConfig       `toml:"session"`
	Claude          ClaudeConfig        `toml:"claude"`
	RemoteBrowser   RemoteBrowserConfig `toml:"remote_browser"`
	Secret          SecretConfig        `toml:"secret"`
	DevMode         bool                `toml:"dev_mode"`
	Templates       []RoleTemplate      `toml:"templates" json:"templates"`
	PromptTemplates []PromptTemplate    `toml:"prompt_templates" json:"prompt_templates"`
	LearningInbox   LearningInboxConfig `toml:"learning_inbox,omitempty"`
	// IdleCompact holds the thresholds of the idle_compact experimental feature.
	IdleCompact IdleCompactConfig `toml:"idle_compact,omitempty"`
	// Retention controls automatic deletion of old logs / OTel rows / streams.
	Retention RetentionConfig `toml:"retention" json:"retention"`
	// Experimental holds opt-in feature flags (see internal/experimental).
	Experimental map[string]bool `toml:"experimental,omitempty" json:"experimental,omitempty"`
}

// RetentionConfig sets how many days data is kept. A value <= 0 means the
// category is never deleted.
type RetentionConfig struct {
	LogDays    int `toml:"log_days" json:"log_days"`
	OtelDays   int `toml:"otel_days" json:"otel_days"`
	StreamDays int `toml:"stream_days" json:"stream_days"`
}

type ServerConfig struct {
	Port        int    `toml:"port"`
	FrontendDir string `toml:"frontend_dir"`
	// AllowedHosts lists extra hostnames (exact match, no wildcards) accepted
	// in the Host header. localhost and literal IP addresses are always allowed.
	AllowedHosts []string `toml:"allowed_hosts,omitempty"`
}

// RemoteBrowserConfig configures the agmux-managed Chrome (remote browser).
// All fields are optional; zero values select defaults.
type RemoteBrowserConfig struct {
	// ChromePath is the Chrome executable. Default: macOS Google Chrome.
	ChromePath string `toml:"chrome_path" json:"chrome_path,omitempty"`
	// DebugPort is the CDP port (bound to 127.0.0.1 only). Default: 9223.
	DebugPort int `toml:"debug_port" json:"debug_port,omitempty"`
	// ProfileDir is the dedicated user-data-dir. Default: ~/.agmux/remote-browser/profile.
	ProfileDir string `toml:"profile_dir" json:"profile_dir,omitempty"`
}

// DefaultChromePath is the Chrome executable used when none is configured.
const DefaultChromePath = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

// DefaultRemoteBrowserPort is the CDP port used when none is configured.
// It is deliberately not 9222 so it does not collide with ad-hoc debugging.
const DefaultRemoteBrowserPort = 9223

// EffectiveChromePath returns the configured path or the default.
func (c RemoteBrowserConfig) EffectiveChromePath() string {
	if c.ChromePath == "" {
		return DefaultChromePath
	}
	return c.ChromePath
}

// EffectivePort returns the configured CDP port or the default.
func (c RemoteBrowserConfig) EffectivePort() int {
	if c.DebugPort <= 0 || c.DebugPort > 65535 {
		return DefaultRemoteBrowserPort
	}
	return c.DebugPort
}

// SecretConfig configures the secret store (`agmux secret`).
type SecretConfig struct {
	// DefaultBackend is the backend used when registering a secret without an
	// explicit backend: "keychain" (default) or "file".
	DefaultBackend string `toml:"default_backend,omitempty" json:"default_backend,omitempty"`
	// OPPath is the path to the 1Password CLI (op). Empty means PATH and
	// common install locations.
	OPPath string `toml:"op_path,omitempty" json:"op_path,omitempty"`
	// OPTokenSecret is the name of the agmux secret holding the 1Password
	// service account token. Default "OP_SERVICE_ACCOUNT_TOKEN".
	OPTokenSecret string `toml:"op_token_secret,omitempty" json:"op_token_secret,omitempty"`
}

// EffectiveOPTokenSecret returns the configured token secret name or the default.
func (c SecretConfig) EffectiveOPTokenSecret() string {
	if c.OPTokenSecret == "" {
		return "OP_SERVICE_ACCOUNT_TOKEN"
	}
	return c.OPTokenSecret
}

// EffectiveDefaultBackend returns the configured default backend or "keychain".
func (c SecretConfig) EffectiveDefaultBackend() string {
	if c.DefaultBackend == "" {
		return "keychain"
	}
	return c.DefaultBackend
}

type DaemonConfig struct {
	Interval                           string `toml:"interval"`
	BackgroundTaskNotificationInterval string `toml:"background_task_notification_interval"`
	// BackgroundTaskNotificationEnabled controls whether the periodic
	// "バックグラウンドタスク実行中" notification is sent. *bool is used so we
	// can distinguish "field absent" (treated as enabled for backward compat)
	// from an explicit "false".
	BackgroundTaskNotificationEnabled *bool `toml:"background_task_notification_enabled,omitempty"`
}

// IsBackgroundTaskNotificationEnabled returns true when the periodic
// background-task notification should fire. Defaults to true when the
// underlying *bool is nil (backward compatibility with existing config files).
func (d DaemonConfig) IsBackgroundTaskNotificationEnabled() bool {
	if d.BackgroundTaskNotificationEnabled == nil {
		return true
	}
	return *d.BackgroundTaskNotificationEnabled
}

type SessionConfig struct {
	ClaudeCommand      string `toml:"claude_command"`
	CodexCommand       string `toml:"codex_command"`
	CursorCommand      string `toml:"cursor_command"`
	SystemPrompt       string `toml:"system_prompt"`
	DefaultRole        string `toml:"default_role" json:"default_role,omitempty"`
	DefaultModel       string `toml:"default_model" json:"default_model,omitempty"` // Deprecated: use ClaudeDefaultModel
	ClaudeDefaultModel string `toml:"claude_default_model" json:"claude_default_model,omitempty"`
	CodexDefaultModel  string `toml:"codex_default_model" json:"codex_default_model,omitempty"`
	CursorDefaultModel string `toml:"cursor_default_model" json:"cursor_default_model,omitempty"`
}

// DefaultPermissionMode is the default Claude CLI permission mode.
const DefaultPermissionMode = "bypassPermissions"

// validPermissionModes lists all valid Claude CLI permission modes.
var validPermissionModes = map[string]bool{
	"default":           true,
	"acceptEdits":       true,
	"plan":              true,
	"dontAsk":           true,
	"bypassPermissions": true,
	"auto":              true,
}

// IsValidPermissionMode returns true if the given mode is a valid Claude CLI permission mode.
func IsValidPermissionMode(mode string) bool {
	return validPermissionModes[mode]
}

type ClaudeConfig struct {
	PermissionMode string `toml:"permission_mode"`
}

// LearningInboxConfig configures the learning inbox experimental feature.
type LearningInboxConfig struct {
	// Model used to review finished sessions (default: haiku).
	Model string `toml:"model,omitempty" json:"model,omitempty"`
}

// IdleCompactConfig configures the idle_compact experimental feature: while
// nobody is using agmux, Claude sessions whose context has grown large are sent
// /compact while their prompt cache is still warm. Zero values select the
// defaults below.
type IdleCompactConfig struct {
	// MinContextTokens is the context size (input + cache_read +
	// cache_creation of the latest assistant message) at or above which a
	// session is compacted. Default 250000.
	MinContextTokens int64 `toml:"min_context_tokens,omitempty" json:"min_context_tokens,omitempty"`
	// MinIdleMinutes / MaxIdleMinutes bound the time since the session's last
	// turn ended. The upper bound keeps compaction inside the 1h prompt cache
	// TTL. Defaults 15 / 50.
	MinIdleMinutes int `toml:"min_idle_minutes,omitempty" json:"min_idle_minutes,omitempty"`
	MaxIdleMinutes int `toml:"max_idle_minutes,omitempty" json:"max_idle_minutes,omitempty"`
	// UserAbsentMinutes is how long no human must have sent a message from the
	// Web UI (to any session). Default 15.
	UserAbsentMinutes int `toml:"user_absent_minutes,omitempty" json:"user_absent_minutes,omitempty"`
}

// Defaults of IdleCompactConfig.
const (
	DefaultIdleCompactMinContextTokens  = 250000
	DefaultIdleCompactMinIdleMinutes    = 15
	DefaultIdleCompactMaxIdleMinutes    = 50
	DefaultIdleCompactUserAbsentMinutes = 15
)

// Effective returns c with zero (or negative) fields replaced by defaults.
func (c IdleCompactConfig) Effective() IdleCompactConfig {
	if c.MinContextTokens <= 0 {
		c.MinContextTokens = DefaultIdleCompactMinContextTokens
	}
	if c.MinIdleMinutes <= 0 {
		c.MinIdleMinutes = DefaultIdleCompactMinIdleMinutes
	}
	if c.MaxIdleMinutes <= 0 {
		c.MaxIdleMinutes = DefaultIdleCompactMaxIdleMinutes
	}
	if c.UserAbsentMinutes <= 0 {
		c.UserAbsentMinutes = DefaultIdleCompactUserAbsentMinutes
	}
	return c
}

// ClaudePermissionMode returns the effective permission mode, defaulting to DefaultPermissionMode.
func (c ClaudeConfig) ClaudePermissionMode() string {
	if c.PermissionMode == "" {
		return DefaultPermissionMode
	}
	if !IsValidPermissionMode(c.PermissionMode) {
		return DefaultPermissionMode
	}
	return c.PermissionMode
}

func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Port: 4321,
		},
		Daemon: DaemonConfig{
			Interval:                           "30s",
			BackgroundTaskNotificationInterval: "30m",
		},
		Session: SessionConfig{
			ClaudeCommand: "claude",
			CodexCommand:  "codex",
			CursorCommand: "agent",
		},
		Claude: ClaudeConfig{
			PermissionMode: DefaultPermissionMode,
		},
		Retention: RetentionConfig{LogDays: 14, OtelDays: 30, StreamDays: 30},
	}
}

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".agmux", "config.toml"), nil
}

// ConfigPath returns the path to the config file.
func ConfigPath() (string, error) {
	return configPath()
}

func Save(cfg *Config) error {
	path, err := configPath()
	if err != nil {
		return fmt.Errorf("get config path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create config file: %w", err)
	}
	defer f.Close()
	if err := toml.NewEncoder(f).Encode(cfg); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return nil
}

func Load() (*Config, error) {
	cfg := Default()

	home, err := os.UserHomeDir()
	if err != nil {
		return cfg, nil
	}

	configPath := filepath.Join(home, ".agmux", "config.toml")
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		return cfg, nil
	}

	if _, err := toml.DecodeFile(configPath, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	// Backward compat: if old default_model is set but claude_default_model is not, copy it over.
	if cfg.Session.DefaultModel != "" && cfg.Session.ClaudeDefaultModel == "" {
		cfg.Session.ClaudeDefaultModel = cfg.Session.DefaultModel
	}

	return cfg, nil
}

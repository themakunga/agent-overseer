// Package config loads the optional TOML configuration for Agent Overseer.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Duration is a TOML-friendly time.Duration.
type Duration time.Duration

// UnmarshalText parses strings such as "30s" or "5m".
func (d *Duration) UnmarshalText(text []byte) error {
	parsed, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("parse duration %q: %w", text, err)
	}
	*d = Duration(parsed)
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (d Duration) MarshalText() ([]byte, error) {
	return []byte(time.Duration(d).String()), nil
}

// Config is the root configuration.
type Config struct {
	RefreshInterval Duration  `toml:"refresh_interval"`
	Providers       Providers `toml:"providers"`
}

// Providers groups per-provider settings.
type Providers struct {
	Codex    Codex    `toml:"codex"`
	Claude   Claude   `toml:"claude"`
	Gemini   Gemini   `toml:"gemini"`
	OpenCode OpenCode `toml:"opencode"`
	DeepSeek DeepSeek `toml:"deepseek"`
}

// Codex configures the Codex collector.
type Codex struct {
	Enabled bool   `toml:"enabled"`
	Home    string `toml:"home"`
}

// Claude configures the Claude Code collector.
type Claude struct {
	Enabled       bool   `toml:"enabled"`
	Dir           string `toml:"dir"`
	UseKeychain   bool   `toml:"use_keychain"`
	SessionBudget int64  `toml:"session_token_budget"`
	WeeklyBudget  int64  `toml:"weekly_token_budget"`
}

// Gemini configures the Gemini CLI collector.
type Gemini struct {
	Enabled       bool   `toml:"enabled"`
	Home          string `toml:"home"`
	SessionBudget int64  `toml:"session_token_budget"`
	WeeklyBudget  int64  `toml:"weekly_token_budget"`
}

// OpenCode configures the OpenCode collector.
type OpenCode struct {
	Enabled  bool   `toml:"enabled"`
	Database string `toml:"database"`
}

// DeepSeek configures the DeepSeek Harness collector.
type DeepSeek struct {
	Enabled bool   `toml:"enabled"`
	Home    string `toml:"home"`
}

// Defaults returns a configuration with all providers enabled and paths
// resolved for the current user.
func Defaults() Config {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return Config{
		RefreshInterval: Duration(30 * time.Second),
		Providers: Providers{
			Codex: Codex{
				Enabled: true,
				Home:    envOr("CODEX_HOME", filepath.Join(home, ".codex")),
			},
			Claude: Claude{
				Enabled:     true,
				Dir:         envOr("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude")),
				UseKeychain: true,
			},
			Gemini: Gemini{
				Enabled: true,
				Home:    envOr("GEMINI_CLI_HOME", filepath.Join(home, ".gemini")),
			},
			OpenCode: OpenCode{
				Enabled:  true,
				Database: envOr("OPENCODE_DB", filepath.Join(dataHome(home), "opencode", "opencode.db")),
			},
			DeepSeek: DeepSeek{
				Enabled: true,
				Home:    envOr("DSH_HOME", filepath.Join(home, ".dsh")),
			},
		},
	}
}

// Path returns the default configuration path.
func Path() string {
	if value := os.Getenv("AGENT_OVERSEER_CONFIG"); value != "" {
		return value
	}
	return filepath.Join(configHome(), "agent-overseer", "config.toml")
}

// Load reads the configuration at path. An empty path uses the default
// location, which is optional. An explicitly requested file must exist.
func Load(path string) (Config, string, error) {
	cfg := Defaults()
	explicit := path != ""
	if !explicit {
		path = Path()
	}

	info, err := os.Stat(path)
	switch {
	case err == nil:
		if info.IsDir() {
			return Config{}, path, fmt.Errorf("config path %s is a directory", path)
		}
	case errors.Is(err, os.ErrNotExist) && !explicit:
		return normalize(cfg, filepath.Dir(path), "")
	case err != nil:
		return Config{}, path, fmt.Errorf("inspect config %s: %w", path, err)
	}

	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return Config{}, path, fmt.Errorf("decode config %s: %w", path, err)
	}
	return normalize(cfg, filepath.Dir(path), path)
}

func normalize(cfg Config, base, path string) (Config, string, error) {
	interval := time.Duration(cfg.RefreshInterval)
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	if interval > time.Hour {
		interval = time.Hour
	}
	cfg.RefreshInterval = Duration(interval)

	var err error
	if cfg.Providers.Codex.Home, err = resolve(cfg.Providers.Codex.Home, base); err != nil {
		return Config{}, path, err
	}
	if cfg.Providers.Claude.Dir, err = resolve(cfg.Providers.Claude.Dir, base); err != nil {
		return Config{}, path, err
	}
	if cfg.Providers.Gemini.Home, err = resolve(cfg.Providers.Gemini.Home, base); err != nil {
		return Config{}, path, err
	}
	if cfg.Providers.OpenCode.Database, err = resolve(cfg.Providers.OpenCode.Database, base); err != nil {
		return Config{}, path, err
	}
	if cfg.Providers.DeepSeek.Home, err = resolve(cfg.Providers.DeepSeek.Home, base); err != nil {
		return Config{}, path, err
	}
	return cfg, path, nil
}

func resolve(path, base string) (string, error) {
	if path == "" {
		return "", nil
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~/"))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return filepath.Clean(path), nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func configHome() string {
	if value := os.Getenv("XDG_CONFIG_HOME"); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".config")
}

func dataHome(home string) string {
	if value := os.Getenv("XDG_DATA_HOME"); value != "" {
		return value
	}
	return filepath.Join(home, ".local", "share")
}

package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("GEMINI_CLI_HOME", "")
	t.Setenv("OPENCODE_DB", "")
	cfg := Defaults()
	if !cfg.Providers.Codex.Enabled || !cfg.Providers.Claude.Enabled || !cfg.Providers.OpenCode.Enabled {
		t.Fatal("providers should be enabled by default")
	}
	if time.Duration(cfg.RefreshInterval) != 30*time.Second {
		t.Fatalf("refresh interval = %s", time.Duration(cfg.RefreshInterval))
	}
	if cfg.Providers.Codex.Home == "" || cfg.Providers.OpenCode.Database == "" {
		t.Fatal("default paths should be set")
	}
}

func TestLoadCustomConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `
refresh_interval = "45s"

[providers.codex]
enabled = true
home = "~/codex-home"

[providers.claude]
enabled = false
use_keychain = false
session_token_budget = 1000000

[providers.gemini]
weekly_token_budget = 5000000

[providers.opencode]
database = "usage/opencode.db"
free_only = false
session_token_budget = 1000
weekly_token_budget = 5000
daily_request_budget = 100
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, used, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if used != path {
		t.Fatalf("used path = %q", used)
	}
	if time.Duration(cfg.RefreshInterval) != 45*time.Second {
		t.Fatalf("refresh = %s", time.Duration(cfg.RefreshInterval))
	}
	if cfg.Providers.Codex.Home != filepath.Join(home, "codex-home") {
		t.Fatalf("codex home = %q", cfg.Providers.Codex.Home)
	}
	if cfg.Providers.Claude.Enabled {
		t.Fatal("claude should be disabled")
	}
	if cfg.Providers.Claude.SessionBudget != 1_000_000 {
		t.Fatalf("session budget = %d", cfg.Providers.Claude.SessionBudget)
	}
	if cfg.Providers.OpenCode.Database != filepath.Join(filepath.Dir(path), "usage", "opencode.db") {
		t.Fatalf("OpenCode database = %q", cfg.Providers.OpenCode.Database)
	}
}

func TestLoadMissingExplicitConfig(t *testing.T) {
	_, _, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err == nil {
		t.Fatal("expected an error for an explicit missing config")
	}
}

func TestInvalidDuration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`refresh_interval = "soon"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(path); err == nil {
		t.Fatal("expected a duration error")
	}
}

func TestRefreshIntervalIsClamped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(`refresh_interval = "1s"`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if time.Duration(cfg.RefreshInterval) != 5*time.Second {
		t.Fatalf("refresh = %s, want 5s", time.Duration(cfg.RefreshInterval))
	}
}

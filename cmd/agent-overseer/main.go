package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/themakunga/agent-overseer/internal/collector"
	"github.com/themakunga/agent-overseer/internal/config"
	"github.com/themakunga/agent-overseer/internal/output"
	"github.com/themakunga/agent-overseer/internal/provider/claude"
	"github.com/themakunga/agent-overseer/internal/provider/codex"
	"github.com/themakunga/agent-overseer/internal/provider/gemini"
	"github.com/themakunga/agent-overseer/internal/provider/opencode"
	"github.com/themakunga/agent-overseer/internal/tui"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agent-overseer:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath  = flag.String("config", "", "path to config.toml")
		once        = flag.Bool("once", false, "print usage once and exit")
		asJSON      = flag.Bool("json", false, "print JSON once and exit")
		showVersion = flag.Bool("version", false, "print version and exit")
	)
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		_, _ = fmt.Fprintf(out, "Usage: agent-overseer [flags]\n\n")
		_, _ = fmt.Fprintln(out, "Terminal dashboard for Codex, Claude, Gemini and OpenCode usage.")
		_, _ = fmt.Fprintln(out, "\nFlags:")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Printf("agent-overseer %s (%s, %s)\n", version, commit, date)
		return nil
	}

	cfg, _, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	providers := enabledProviders(cfg)
	source := collector.New(providers...)

	if *once || *asJSON {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		reports := source.Collect(ctx)
		if *asJSON {
			data, err := output.JSON(reports)
			if err != nil {
				return err
			}
			fmt.Println(string(data))
			return nil
		}
		fmt.Println(output.Text(reports, time.Now()))
		return nil
	}

	model := tui.New(cfg, source, version)
	if _, err := tea.NewProgram(model).Run(); err != nil {
		return fmt.Errorf("run dashboard: %w", err)
	}
	return nil
}

func enabledProviders(cfg config.Config) []collector.Provider {
	providers := make([]collector.Provider, 0, 4)
	if cfg.Providers.Codex.Enabled {
		providers = append(providers, codex.New(codex.Options{
			Home: cfg.Providers.Codex.Home,
		}))
	}
	if cfg.Providers.Claude.Enabled {
		providers = append(providers, claude.New(claude.Options{
			Dir:           cfg.Providers.Claude.Dir,
			UseKeychain:   cfg.Providers.Claude.UseKeychain,
			SessionBudget: cfg.Providers.Claude.SessionBudget,
			WeeklyBudget:  cfg.Providers.Claude.WeeklyBudget,
		}))
	}
	if cfg.Providers.Gemini.Enabled {
		providers = append(providers, gemini.New(gemini.Options{
			Home:          cfg.Providers.Gemini.Home,
			SessionBudget: cfg.Providers.Gemini.SessionBudget,
			WeeklyBudget:  cfg.Providers.Gemini.WeeklyBudget,
		}))
	}
	if cfg.Providers.OpenCode.Enabled {
		providers = append(providers, opencode.New(opencode.Options{
			Database:           cfg.Providers.OpenCode.Database,
			FreeOnly:           cfg.Providers.OpenCode.FreeOnly,
			SessionBudget:      cfg.Providers.OpenCode.SessionBudget,
			WeeklyBudget:       cfg.Providers.OpenCode.WeeklyBudget,
			DailyRequestBudget: cfg.Providers.OpenCode.DailyRequestBudget,
		}))
	}
	return providers
}

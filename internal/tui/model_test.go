package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/themakunga/agent-overseer/internal/config"
	"github.com/themakunga/agent-overseer/internal/usage"
)

var testNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestDashboardView(t *testing.T) {
	model := sampleModel()
	content := ansi.Strip(model.View().Content)
	for _, want := range []string{"AGENT OVERSEER", "CODEX", "CLAUDE", "GEMINI", "OPENCODE", "61%", "75%"} {
		if !strings.Contains(content, want) {
			t.Errorf("view does not contain %q\n%s", want, content)
		}
	}
}

func TestDashboardUsesSingleColumn(t *testing.T) {
	model := sampleModel()
	content := ansi.Strip(model.dashboardView(118, 36))
	lines := strings.Split(content, "\n")
	var headings []int
	for index, line := range lines {
		for _, name := range []string{"CODEX", "CLAUDE", "GEMINI", "OPENCODE"} {
			if strings.Contains(line, name) {
				headings = append(headings, index)
			}
		}
	}
	if len(headings) != 4 {
		t.Fatalf("expected four provider headings, got %d", len(headings))
	}
	for index := 1; index < len(headings); index++ {
		if headings[index] <= headings[index-1] {
			t.Fatalf("provider headings are not vertically ordered: %v", headings)
		}
	}
}

func TestCardWidthIsStable(t *testing.T) {
	model := sampleModel()
	report := model.reports[0]
	card := ansi.Strip(model.renderCard(report, 58, true))
	for _, line := range strings.Split(card, "\n") {
		if got := len([]rune(line)); got != 58 {
			t.Errorf("card line width = %d, want 58: %q", got, line)
		}
	}
}

func TestOpenCodeCardShowsTokenCounts(t *testing.T) {
	model := sampleModel()
	model.selected = 3
	card := ansi.Strip(model.renderCard(*model.current(), 58, true))
	lines := strings.Split(card, "\n")
	if len(lines) != cardHeight {
		t.Fatalf("card height = %d, want %d", len(lines), cardHeight)
	}
	for i, want := range []string{
		"5.7m tokens  Read 5m · Write 700k",
		"4.5m tokens  Read 4m · Write 500k",
		"4.2m tokens  Read 4m · Write 200k",
	} {
		if !strings.Contains(lines[i+1], want) {
			t.Errorf("row %d does not show %q: %s", i+1, want, lines[i+1])
		}
	}
	if strings.ContainsAny(card, "░█%") {
		t.Fatalf("OpenCode card shows a quota: %s", card)
	}
	narrow := ansi.Strip(model.renderCard(*model.current(), 32, true))
	for _, want := range []string{"All time", "R 5m W 700k", "Enter for model speeds"} {
		if !strings.Contains(narrow, want) {
			t.Errorf("narrow card missing %q:\n%s", want, narrow)
		}
	}
	detail := ansi.Strip(model.detailView(58, 24))
	for _, want := range []string{"local/reasoning", "Read 1m · Write 200k", "18.5 tok/s", "local/flash", "42.0 tok/s"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detail missing %q:\n%s", want, detail)
		}
	}
}

func TestKeyNavigationAndDetail(t *testing.T) {
	model := sampleModel()
	updated, _ := model.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	model = updated.(Model)
	if model.selected != 1 {
		t.Fatalf("selected = %d", model.selected)
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(Model)
	if !model.detail {
		t.Fatal("detail should be open")
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	model = updated.(Model)
	if model.detail {
		t.Fatal("detail should be closed")
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
	model = updated.(Model)
	if !model.help {
		t.Fatal("help should be open")
	}
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	model = updated.(Model)
	if model.help {
		t.Fatal("help should be closed")
	}
	_, command := model.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if command == nil {
		t.Fatal("q should return a quit command")
	}
}

func TestDetailViewContainsModels(t *testing.T) {
	model := sampleModel()
	model.detail = true
	model.selected = 3
	content := ansi.Strip(model.View().Content)
	if !strings.Contains(content, "MODELS") || !strings.Contains(content, "local/reasoning") || !strings.Contains(content, "5.7m tokens") {
		t.Fatalf("detail view missing model data:\n%s", content)
	}
}

func TestMergeReportsKeepsPreviousUsageOnError(t *testing.T) {
	previous := []usage.Report{{
		ID:     "codex",
		Status: usage.StatusLive,
		Windows: []usage.Window{{
			ID:      "session",
			Percent: 10,
		}},
	}}
	incoming := []usage.Report{{
		ID:     "codex",
		Status: usage.StatusError,
		Error:  "network down",
	}}
	merged := mergeReports(previous, incoming)
	if len(merged) != 1 || merged[0].Error != "network down" {
		t.Fatalf("merged = %+v", merged)
	}
	if merged[0].Windows[0].Percent != 10 || !merged[0].Stale {
		t.Fatalf("previous usage was not preserved: %+v", merged[0])
	}
}

func TestRefreshKeepsSelectedProviderWhenReportsDisappear(t *testing.T) {
	model := sampleModel()
	model.selected = 1
	model.detail = true
	updated, _ := model.Update(reportsMsg{reports: model.reports[1:]})
	model = updated.(Model)
	if model.selected != 0 || !model.detail {
		t.Fatalf("selected = %d, detail = %v", model.selected, model.detail)
	}
	updated, _ = model.Update(reportsMsg{reports: model.reports[1:]})
	if updated.(Model).detail {
		t.Fatal("detail remained open after the selected provider disappeared")
	}
}

func sampleModel() Model {
	model := New(config.Defaults(), nil, "test")
	model.width = 120
	model.height = 40
	model.loading = false
	model.now = func() time.Time { return testNow }
	model.lastFetch = testNow
	model.nextFetch = testNow.Add(10 * time.Second)
	sessionReset := testNow.Add(3 * time.Hour)
	weeklyReset := testNow.Add(4 * 24 * time.Hour)
	model.reports = []usage.Report{
		{
			ID: "codex", Name: "Codex", Vendor: "OpenAI", Plan: "plus", Status: usage.StatusLive,
			UpdatedAt: testNow,
			Windows: []usage.Window{
				{ID: "session", Label: "5h", Name: "Session", Unit: "percent", Percent: 61, Used: 61, Limit: 100, ResetsAt: &sessionReset},
				{ID: "weekly", Label: "7d", Name: "Weekly", Unit: "percent", Percent: 75, Used: 75, Limit: 100, ResetsAt: &weeklyReset},
			},
			SessionTokens: usage.Tokens{Input: 1000, Output: 100},
			WeeklyTokens:  usage.Tokens{Input: 5000, Output: 500},
		},
		{
			ID: "claude", Name: "Claude", Vendor: "Anthropic", Status: usage.StatusPartial,
			UpdatedAt: testNow,
			Windows: []usage.Window{
				{ID: "session", Label: "5h", Name: "Session", Unit: "tokens", Used: 2000, Percent: -1},
				{ID: "weekly", Label: "7d", Name: "Weekly", Unit: "tokens", Used: 9000, Percent: -1},
			},
			SessionTokens: usage.Tokens{Input: 2000, Output: 200},
			WeeklyTokens:  usage.Tokens{Input: 9000, Output: 900},
		},
		{
			ID: "gemini", Name: "Gemini", Vendor: "Google", Status: usage.StatusLive,
			UpdatedAt: testNow,
			Windows: []usage.Window{
				{ID: "tier-pro", Label: "1d", Name: "Pro", Unit: "percent", Percent: 25, Used: 25, Limit: 100, ResetsAt: &sessionReset},
				{ID: "tier-flash", Label: "1d", Name: "Flash", Unit: "percent", Percent: 50, Used: 50, Limit: 100, ResetsAt: &sessionReset},
			},
			SessionTokens: usage.Tokens{Input: 3000, Output: 300},
			WeeklyTokens:  usage.Tokens{Input: 7000, Output: 700},
		},
		{
			ID: "opencode", Name: "OpenCode", Vendor: "OpenCode", Plan: "local models", Status: usage.StatusPartial,
			UpdatedAt: testNow,
			Windows: []usage.Window{
				{ID: "all_time", Label: "All time", Name: "Total", Unit: "tokens", Used: 5_700_123, Percent: -1, Tokens: usage.Tokens{Input: 5_000_123, Output: 700_000}},
				{ID: "weekly", Label: "7d", Name: "Weekly", Unit: "tokens", Used: 4_500_000, Percent: -1, Tokens: usage.Tokens{Input: 4_000_000, Output: 500_000}},
				{ID: "session", Label: "5h", Name: "Session", Unit: "tokens", Used: 4_200_000, Percent: -1, Tokens: usage.Tokens{Input: 1_000_000, Output: 200_000, CacheRead: 3_000_000}},
			},
			SessionTokens: usage.Tokens{Input: 1_000_000, Output: 200_000, CacheRead: 3_000_000},
			WeeklyTokens:  usage.Tokens{Input: 4_000_000, Output: 500_000},
			Models: []usage.ModelUsage{
				{Provider: "local", Model: "reasoning", Requests: 12, Tokens: usage.Tokens{Input: 1_000_000, Output: 200_000}, TokensPerSecond: 18.5, LastUsed: testNow},
				{Provider: "local", Model: "flash", Requests: 5, Tokens: usage.Tokens{Input: 500_000, Output: 40_000}, TokensPerSecond: 42, LastUsed: testNow},
			},
		},
	}
	return model
}

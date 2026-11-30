package output

import (
	"strings"
	"testing"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

func TestText(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	reports := []usage.Report{{
		ID: "codex", Name: "Codex", Vendor: "OpenAI", Plan: "plus", Status: usage.StatusLive,
		Windows: []usage.Window{
			{ID: "session", Label: "5h", Name: "Session", Unit: "percent", Percent: 61, Tokens: usage.Tokens{Input: 1000, Output: 100}},
			{ID: "weekly", Label: "7d", Name: "Weekly", Unit: "percent", Percent: 75},
		},
	}}
	text := Text(reports, now)
	for _, want := range []string{"AGENT OVERSEER", "CODEX", "61%", "75%"} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
}

func TestJSON(t *testing.T) {
	data, err := JSON([]usage.Report{{ID: "codex", Name: "Codex"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"id": "codex"`) {
		t.Fatalf("json = %s", data)
	}
}

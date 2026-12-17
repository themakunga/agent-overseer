package deepseek

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/themakunga/agent-overseer/internal/usage"
)

func TestFetchCachedSessionTotals(t *testing.T) {
	home := t.TempDir()
	provider := New(home)
	report, err := provider.Fetch(context.Background())
	if err != nil || report.Status != usage.StatusNoData {
		t.Fatalf("missing cache: report = %+v, error = %v", report, err)
	}
	sessions := filepath.Join(home, "storages", "session_projcache", "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"current.json":  `{"version":7,"record":{"rows":{"tokenUsage":{"ver":1,"seq":42,"val":{"totals":{"uncachedInputTokens":30,"cacheReadTokens":70,"cacheWriteTokens":5,"outputTokens":18}}}}}}`,
		"legacy.json":   `{"rows":{"tokenUsage":{"totals":{"uncachedInputTokens":40,"cacheReadTokens":80,"cacheWriteTokens":2,"outputTokens":8}}}}`,
		"invalid.json":  `{"rows":`,
		"negative.json": `{"rows":{"tokenUsage":{"totals":{"uncachedInputTokens":-1,"outputTokens":999}}}}`,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(sessions, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report, err = provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	window, ok := report.Window("all_time")
	want := usage.Tokens{Input: 70, CacheRead: 150, CacheWrite: 7, Output: 26}
	if !ok || report.Status != usage.StatusPartial || window.Tokens != want || window.Used != 253 || window.HasPercent() || len(report.Windows) != 1 {
		t.Fatalf("report = %+v", report)
	}
}

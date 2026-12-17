package opencode

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestFetchLocalModelsOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{
		// Include an unused model and a model with recorded usage.
		"provider": {"local": {"models": {"unused": {}, "flash": {},}}},
	}`)
	path := createDatabase(t)
	provider := New(Options{
		Database: path,
		Now:      func() time.Time { return fixedNow },
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "partial" {
		t.Fatalf("status = %s, error = %s", report.Status, report.Error)
	}
	if report.SessionTokens.Total() != 2270 || report.SessionRequests != 1 {
		t.Fatalf("session usage = %+v, %d requests", report.SessionTokens, report.SessionRequests)
	}
	if report.WeeklyTokens.Total() != 2890 || report.WeeklyRequests != 2 {
		t.Fatalf("weekly usage = %+v, %d requests", report.WeeklyTokens, report.WeeklyRequests)
	}
	if len(report.Models) != 3 ||
		report.Models[0].Provider != "local" || report.Models[0].Model != "reasoning" ||
		report.Models[0].TokensPerSecond != 110 ||
		report.Models[1].Provider != "local" || report.Models[1].Model != "flash" ||
		report.Models[1].Tokens.Total() != 1130 || report.Models[1].Requests != 2 ||
		report.Models[1].TokensPerSecond != 0 ||
		report.Models[2].Model != "unused" || !report.Models[2].Tokens.Empty() || report.Models[2].Requests != 0 {
		t.Fatalf("models = %+v", report.Models)
	}
	total, ok := report.Window("all_time")
	if !ok || total.Tokens.Total() != 3400 || total.Requests != 3 || total.HasPercent() || total.Limit != 0 {
		t.Fatalf("all-time window = %+v", total)
	}
	session, _ := report.Window("session")
	if session.Used != 2270 || session.Unit != "tokens" {
		t.Fatalf("session window = %+v", session)
	}
	if report.Windows[0].ID != "all_time" {
		t.Fatalf("first window = %+v", report.Windows[0])
	}
}

func TestFetchRetainsUsageAfterRollingWindowsExpire(t *testing.T) {
	provider := New(Options{
		Database: createDatabase(t),
		Now:      func() time.Time { return fixedNow.Add(14 * 24 * time.Hour) },
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	total, ok := report.Window("all_time")
	if !ok || total.Tokens.Total() != 3400 || report.Status != "partial" || !report.HasUsage() {
		t.Fatalf("historical report = %+v", report)
	}
	if !report.WeeklyTokens.Empty() || !report.SessionTokens.Empty() || report.WeeklyRequests != 0 || report.SessionRequests != 0 {
		t.Fatalf("expired windows contain usage: %+v", report.Windows)
	}
}

func TestFetchMissingDatabase(t *testing.T) {
	provider := New(Options{
		Database: filepath.Join(t.TempDir(), "missing.db"),
		Now:      func() time.Time { return fixedNow },
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "no_data" {
		t.Fatalf("status = %s", report.Status)
	}
}

func createDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`
		CREATE TABLE session_message (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			type TEXT NOT NULL,
			seq INTEGER NOT NULL,
			time_created INTEGER NOT NULL,
			time_updated INTEGER NOT NULL,
			data TEXT NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}

	insert := func(id, provider, model string, cost float64, at time.Time, input, output int64) {
		t.Helper()
		data := fmt.Sprintf(`{"model":{"id":%q,"providerID":%q},"tokens":{"input":%d,"output":%d,"reasoning":%d,"cache":{"read":50,"write":0}},"cost":%v}`,
			model, provider, input, output, int64(20), cost)
		if _, err := db.Exec(`INSERT INTO session_message (id, session_id, type, seq, time_created, time_updated, data) VALUES (?, 'ses', 'assistant', 0, ?, ?, ?)`,
			id, at.UnixMilli(), at.UnixMilli(), data); err != nil {
			t.Fatal(err)
		}
	}

	insert("1", "opencode", "deepseek-v4.1-flash-free", 0, fixedNow.Add(-time.Hour), 1000, 100)
	insert("2", "local", "reasoning", 0, fixedNow.Add(-2*time.Hour), 2000, 200)
	insert("3", "opencode", "premium-model", 0.25, fixedNow.Add(-3*time.Hour), 3000, 300)
	insert("4", "local", "flash", 0, fixedNow.Add(-48*time.Hour), 500, 50)
	insert("5", "openrouter", "seaglass-alpha-free", 0, fixedNow.Add(-time.Hour), 1000, 100)
	insert("6", "opencode", "zero-cost-without-free-suffix", 0, fixedNow.Add(-time.Hour), 1000, 100)
	insert("7", "local", "flash", 0, fixedNow.Add(-10*24*time.Hour), 400, 40)
	insert("8", "opencode", "older-hosted-free", 0, fixedNow.Add(-10*24*time.Hour), 1000, 100)
	if _, err := db.Exec(`UPDATE session_message SET data = json_set(data, '$.time', json(?)) WHERE id = '2'`,
		`{"firstToken":1000,"streamed":3000}`); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fixedNow, fixedNow); err != nil {
		t.Fatal(err)
	}
	return path
}

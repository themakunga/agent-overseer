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

func TestFetchFreeModelsOnly(t *testing.T) {
	path := createDatabase(t)
	provider := New(Options{
		Database: path,
		FreeOnly: true,
		Now:      func() time.Time { return fixedNow },
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "partial" {
		t.Fatalf("status = %s, error = %s", report.Status, report.Error)
	}
	if report.SessionTokens.Total() != 3440 {
		t.Fatalf("session tokens = %d, want 3440", report.SessionTokens.Total())
	}
	if report.WeeklyTokens.Total() != 4060 {
		t.Fatalf("weekly tokens = %d, want 4060", report.WeeklyTokens.Total())
	}
	if len(report.Models) != 3 {
		t.Fatalf("models = %+v", report.Models)
	}
	session, _ := report.Window("session")
	if session.Used != 3440 || session.Unit != "tokens" {
		t.Fatalf("session window = %+v", session)
	}
}

func TestFetchIncludesPaidWhenRequested(t *testing.T) {
	path := createDatabase(t)
	provider := New(Options{
		Database: path,
		FreeOnly: false,
		Now:      func() time.Time { return fixedNow },
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.WeeklyTokens.Total() != 7430 {
		t.Fatalf("weekly tokens = %d, want 7430", report.WeeklyTokens.Total())
	}
	if len(report.Models) != 4 {
		t.Fatalf("models = %+v", report.Models)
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
	insert("2", "local", "coder", 0, fixedNow.Add(-2*time.Hour), 2000, 200)
	insert("3", "opencode", "premium-model", 0.25, fixedNow.Add(-3*time.Hour), 3000, 300)
	insert("4", "opencode", "seaglass-alpha-free", 0, fixedNow.Add(-48*time.Hour), 500, 50)
	if err := os.Chtimes(path, fixedNow, fixedNow); err != nil {
		t.Fatal(err)
	}
	return path
}

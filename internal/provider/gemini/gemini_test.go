package gemini

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestFetchLocalSessions(t *testing.T) {
	home := t.TempDir()
	writeSessions(t, home)
	provider := New(Options{Home: home, Now: func() time.Time { return fixedNow }})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "partial" {
		t.Fatalf("status = %s, error = %s", report.Status, report.Error)
	}
	if report.SessionTokens.Total() != 1680 {
		t.Fatalf("session tokens = %d", report.SessionTokens.Total())
	}
	if len(report.Models) != 2 {
		t.Fatalf("models = %+v", report.Models)
	}
	session, _ := report.Window("session")
	if session.Unit != "tokens" || session.Used != 1680 {
		t.Fatalf("session window = %+v", session)
	}
}

func TestFetchQuotaBuckets(t *testing.T) {
	home := t.TempDir()
	writeSessions(t, home)
	writeOAuth(t, home)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer google-token" {
			t.Errorf("authorization = %q", got)
		}
		_, _ = fmt.Fprintf(writer, `{"buckets":[
			{"modelId":"gemini-3-pro-preview","remainingFraction":0.75,"resetTime":%q},
			{"modelId":"gemini-3-pro","remainingFraction":0.9,"resetTime":%q},
			{"modelId":"gemini-3-flash-preview","remainingFraction":0.5,"resetTime":%q}
		]}`, fixedNow.Add(6*time.Hour).Format(time.RFC3339), fixedNow.Add(6*time.Hour).Format(time.RFC3339), fixedNow.Add(4*time.Hour).Format(time.RFC3339))
	}))
	defer server.Close()

	provider := New(Options{
		Home:     home,
		QuotaURL: server.URL,
		Client:   server.Client(),
		Now:      func() time.Time { return fixedNow },
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "live" {
		t.Fatalf("status = %s, error = %s", report.Status, report.Error)
	}
	if len(report.Windows) < 2 {
		t.Fatalf("windows = %+v", report.Windows)
	}
	if report.Windows[0].Name != "Pro" || report.Windows[0].Percent != 25 {
		t.Fatalf("pro window = %+v", report.Windows[0])
	}
	if report.Windows[1].Name != "Flash" || report.Windows[1].Percent != 50 {
		t.Fatalf("flash window = %+v", report.Windows[1])
	}
}

func TestParseJSONLSession(t *testing.T) {
	data := []byte(`{"timestamp":"2026-11-30T11:00:00Z","model":"gemini-3-flash","tokens":{"input":10,"output":5}}
{"timestamp":"2026-11-30T11:10:00Z","model":"gemini-3-flash","tokens":{"input":20,"output":10,"total":30}}
`)
	events := parseSession(data, ".jsonl", fixedNow)
	if len(events) != 2 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Tokens.Total() != 15 || events[1].Tokens.Total() != 30 {
		t.Fatalf("events = %+v", events)
	}
}

func writeSessions(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, "tmp", "project", "chats")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf(`{"messages":[
		{"timestamp":%q,"type":"gemini","model":"gemini-3-pro","tokens":{"input":1000,"output":100,"thoughts":20,"total":1120}},
		{"timestamp":%q,"type":"gemini","model":"gemini-3-flash","tokens":{"input":500,"output":50,"cached":10}}
	]}`, fixedNow.Add(-time.Hour).Format(time.RFC3339), fixedNow.Add(-2*time.Hour).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(dir, "session-test.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeOAuth(t *testing.T, home string) {
	t.Helper()
	data := `{"access_token":"google-token","expiry_date":9999999999999}`
	if err := os.WriteFile(filepath.Join(home, "oauth_creds.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

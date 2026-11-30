package claude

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

func TestFetchLiveQuotaAndLocalTokens(t *testing.T) {
	dir := t.TempDir()
	writeCredentials(t, dir)
	writeTranscript(t, dir)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer claude-token" {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("anthropic-beta"); got != "oauth-2025-04-20" {
			t.Errorf("beta header = %q", got)
		}
		_, _ = fmt.Fprintf(writer, `{
			"five_hour": {"utilization": 22.5, "resets_at": %q},
			"seven_day": {"utilization": 10, "resets_at": %q}
		}`, fixedNow.Add(2*time.Hour).Format(time.RFC3339), fixedNow.Add(5*24*time.Hour).Format(time.RFC3339))
	}))
	defer server.Close()

	provider := New(Options{
		Dir:         dir,
		UsageURL:    server.URL,
		Client:      server.Client(),
		Now:         func() time.Time { return fixedNow },
		UseKeychain: false,
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "live" {
		t.Fatalf("status = %s, error = %s", report.Status, report.Error)
	}
	session, ok := report.Window("session")
	if !ok || session.Percent != 22.5 {
		t.Fatalf("session = %+v", session)
	}
	if session.Tokens.Total() != 165 {
		t.Fatalf("session tokens = %d, want 165", session.Tokens.Total())
	}
	weekly, _ := report.Window("weekly")
	if weekly.Percent != 10 {
		t.Fatalf("weekly percent = %v", weekly.Percent)
	}
	if weekly.Tokens.Total() != 1265 {
		t.Fatalf("weekly tokens = %d, want 1265", weekly.Tokens.Total())
	}
	if len(report.Models) != 1 || report.Models[0].Requests != 2 {
		t.Fatalf("models = %+v", report.Models)
	}
}

func TestFetchCachesQuotaAfterRateLimit(t *testing.T) {
	dir := t.TempDir()
	writeCredentials(t, dir)
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		requests++
		if requests > 1 {
			http.Error(writer, "rate limited", http.StatusTooManyRequests)
			return
		}
		_, _ = fmt.Fprintf(writer, `{"five_hour":{"utilization":30,"resets_at":%q},"seven_day":{"utilization":20,"resets_at":%q}}`,
			fixedNow.Add(time.Hour).Format(time.RFC3339), fixedNow.Add(48*time.Hour).Format(time.RFC3339))
	}))
	defer server.Close()

	now := fixedNow
	provider := New(Options{
		Dir:         dir,
		UsageURL:    server.URL,
		Client:      server.Client(),
		Now:         func() time.Time { return now },
		CacheTTL:    time.Minute,
		UseKeychain: false,
	})
	first, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "live" {
		t.Fatalf("first status = %s", first.Status)
	}
	now = fixedNow.Add(2 * time.Minute)
	second, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if second.Status != "partial" || !second.Stale {
		t.Fatalf("second status = %s stale=%v", second.Status, second.Stale)
	}
	if requests != 2 {
		t.Fatalf("requests = %d", requests)
	}
}

func TestFetchWithoutCredentialsIsNoData(t *testing.T) {
	provider := New(Options{
		Dir:         t.TempDir(),
		Now:         func() time.Time { return fixedNow },
		UseKeychain: false,
	})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "no_data" {
		t.Fatalf("status = %s", report.Status)
	}
	if report.Note == "" {
		t.Fatal("expected an explanatory note")
	}
}

func writeCredentials(t *testing.T, dir string) {
	t.Helper()
	data := `{"claudeAiOauth":{"accessToken":"claude-token"}}`
	if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTranscript(t *testing.T, dir string) {
	t.Helper()
	root := filepath.Join(dir, "projects", "-Users-test")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	first := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_1","model":"claude-sonnet","usage":{"input_tokens":100,"output_tokens":10,"cache_read_input_tokens":50,"cache_creation_input_tokens":5}}}`, fixedNow.Add(-time.Hour).Format(time.RFC3339))
	second := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_2","model":"claude-sonnet","usage":{"input_tokens":1000,"output_tokens":100}}}`, fixedNow.Add(-10*time.Hour).Format(time.RFC3339))
	duplicate := fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_1","model":"claude-sonnet","usage":{"input_tokens":100,"output_tokens":10,"cache_read_input_tokens":50,"cache_creation_input_tokens":5}}}`, fixedNow.Add(-time.Hour).Format(time.RFC3339))
	for name, content := range map[string]string{"a.jsonl": first + "\n" + second + "\n", "b.jsonl": duplicate + "\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

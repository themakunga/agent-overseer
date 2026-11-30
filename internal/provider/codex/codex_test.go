package codex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestFetchLiveQuotaAndTokens(t *testing.T) {
	home := t.TempDir()
	writeAuth(t, home)
	writeRollout(t, home, rolloutFixture(fixedNow))

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("authorization = %q", got)
		}
		if got := request.Header.Get("ChatGPT-Account-Id"); got != "account-1" {
			t.Errorf("account header = %q", got)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(writer, `{
			"plan_type": "plus",
			"rate_limit": {
				"primary_window": {"used_percent": 61, "limit_window_seconds": 18000, "reset_at": %d},
				"secondary_window": {"used_percent": 75, "limit_window_seconds": 604800, "reset_at": %d}
			}
		}`, fixedNow.Add(3*time.Hour).Unix(), fixedNow.Add(4*24*time.Hour).Unix())
	}))
	defer server.Close()

	provider := New(Options{Home: home, UsageURL: server.URL, Client: server.Client(), Now: func() time.Time { return fixedNow }})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "live" {
		t.Fatalf("status = %s, error = %s", report.Status, report.Error)
	}
	if report.Plan != "plus" {
		t.Fatalf("plan = %q", report.Plan)
	}
	session, ok := report.Window("session")
	if !ok || session.Percent != 61 {
		t.Fatalf("session window = %+v", session)
	}
	weekly, ok := report.Window("weekly")
	if !ok || weekly.Percent != 75 {
		t.Fatalf("weekly window = %+v", weekly)
	}
	if session.Tokens.Total() != 1100 {
		t.Fatalf("session tokens = %d", session.Tokens.Total())
	}
	if weekly.Tokens.Total() != 1210 {
		t.Fatalf("weekly tokens = %d", weekly.Tokens.Total())
	}
}

func TestFetchFallsBackToRolloutQuota(t *testing.T) {
	home := t.TempDir()
	writeAuth(t, home)
	writeRollout(t, home, rolloutFixture(fixedNow))

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	provider := New(Options{Home: home, UsageURL: server.URL, Client: server.Client(), Now: func() time.Time { return fixedNow }})
	report, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "partial" {
		t.Fatalf("status = %s", report.Status)
	}
	if !report.Stale {
		t.Fatal("rollout quota should be marked stale")
	}
	session, _ := report.Window("session")
	if session.Percent != 61 {
		t.Fatalf("session percent = %v", session.Percent)
	}
}

func TestFetchReadsAppendedLinesOnce(t *testing.T) {
	home := t.TempDir()
	writeAuth(t, home)
	path := writeRollout(t, home, rolloutFixture(fixedNow))

	server := okServer()
	defer server.Close()
	provider := New(Options{Home: home, UsageURL: server.URL, Client: server.Client(), Now: func() time.Time { return fixedNow }})

	first, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.WeeklyTokens.Total() != second.WeeklyTokens.Total() {
		t.Fatalf("rescan changed totals: %d -> %d", first.WeeklyTokens.Total(), second.WeeklyTokens.Total())
	}

	appendLine(t, path, fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":50,"output_tokens":5,"total_tokens":55}}}}`, fixedNow.Add(-30*time.Minute).Format(time.RFC3339)))
	third, err := provider.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := third.WeeklyTokens.Total(); got != second.WeeklyTokens.Total()+55 {
		t.Fatalf("weekly total = %d, want %d", got, second.WeeklyTokens.Total()+55)
	}
}

func rolloutFixture(now time.Time) string {
	line := func(at time.Time, input, output int64) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"input_tokens":%d,"cached_input_tokens":20,"output_tokens":%d,"total_tokens":%d}},"rate_limits":{"primary":{"used_percent":61,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":75,"window_minutes":10080,"resets_at":%d},"plan_type":"plus"}}}`,
			at.Format(time.RFC3339), input, output, input+output, now.Add(3*time.Hour).Unix(), now.Add(4*24*time.Hour).Unix())
	}
	return strings.Join([]string{
		line(now.Add(-time.Hour), 1000, 100),
		line(now.Add(-10*time.Hour), 100, 10),
		line(now.Add(-8*24*time.Hour), 10, 1),
	}, "\n") + "\n"
}

func writeAuth(t *testing.T, home string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	data := `{"auth_mode":"chatgpt","tokens":{"access_token":"test-token","account_id":"account-1"}}`
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeRollout(t *testing.T, home, content string) string {
	t.Helper()
	path := filepath.Join(home, "sessions", "2026", "11", "30", "rollout-test.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if _, err := file.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

func okServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(writer, `{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":61,"limit_window_seconds":18000,"reset_at":%d},"secondary_window":{"used_percent":75,"limit_window_seconds":604800,"reset_at":%d}}}`,
			fixedNow.Add(3*time.Hour).Unix(), fixedNow.Add(4*24*time.Hour).Unix())
	}))
}

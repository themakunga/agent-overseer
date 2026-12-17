package format

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/themakunga/agent-overseer/internal/usage"
)

func TestTokens(t *testing.T) {
	tests := map[int64]string{
		0:             "0",
		999:           "999",
		1_000:         "1k",
		1_250:         "1.3k",
		1_300:         "1.3k",
		999_950:       "1m",
		1_000_000:     "1m",
		1_450_000:     "1.5m",
		999_950_000:   "1B",
		1_000_000_000: "1B",
	}
	for input, want := range tests {
		if got := Tokens(input); got != want {
			t.Errorf("Tokens(%d) = %q, want %q", input, got, want)
		}
	}
}

func TestDuration(t *testing.T) {
	tests := map[time.Duration]string{
		0:                            "now",
		30 * time.Second:             "30s",
		12 * time.Minute:             "12m",
		3*time.Hour + 12*time.Minute: "3h 12m",
		4*24*time.Hour + 2*time.Hour: "4d 02h",
	}
	for input, want := range tests {
		if got := Duration(input); got != want {
			t.Errorf("Duration(%s) = %q, want %q", input, got, want)
		}
	}
}

func TestGauge(t *testing.T) {
	filled, empty := Gauge(50, 10)
	if got := lipgloss.Width(filled + empty); got != 10 {
		t.Fatalf("gauge width = %d, want 10", got)
	}
	if filled == "" {
		t.Fatal("expected a filled gauge")
	}
	_, empty = Gauge(-1, 7)
	if empty != strings.Repeat("░", 7) {
		t.Fatalf("unknown gauge = %q", empty)
	}
}

func TestGaugePartialCellDoesNotPanic(t *testing.T) {
	filled, empty := Gauge(18, 56)
	if got := lipgloss.Width(filled + empty); got != 56 {
		t.Fatalf("gauge width = %d, want 56", got)
	}
}

func TestGaugeAllPercentages(t *testing.T) {
	for width := 1; width <= 140; width++ {
		for n := 0; n <= 10000; n++ {
			filled, empty := Gauge(float64(n)/100, width)
			if got := lipgloss.Width(filled + empty); got != width {
				t.Fatalf("Gauge(%v, %d) width = %d", float64(n)/100, width, got)
			}
		}
	}
}

func TestWindowValue(t *testing.T) {
	percent := usage.Window{Unit: "percent", Percent: 61}
	if got := WindowValue(percent); got != "61%" {
		t.Errorf("percent value = %q", got)
	}
	tokens := usage.Window{Unit: "tokens", Used: 1_200_000, Percent: -1}
	if got := WindowValue(tokens); got != "1.2m tok" {
		t.Errorf("token value = %q", got)
	}
	requests := usage.Window{Unit: "requests", Used: 14}
	if got := WindowValue(requests); got != "14 req" {
		t.Errorf("request value = %q", got)
	}
}

func TestJoinBetween(t *testing.T) {
	got := JoinBetween("left", "right", 20)
	if lipgloss.Width(got) != 20 {
		t.Fatalf("width = %d, content %q", lipgloss.Width(got), got)
	}
}

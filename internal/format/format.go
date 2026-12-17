// Package format contains presentation helpers shared by the TUI and the
// non-interactive output.
package format

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/themakunga/agent-overseer/internal/usage"
)

// Tokens formats a token count with a binary-free, compact suffix.
func Tokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return trim(float64(n)/1_000_000_000, 1) + "B"
	case n >= 1_000_000:
		return trim(float64(n)/1_000_000, 1) + "M"
	case n >= 1_000:
		return trim(float64(n)/1_000, 1) + "k"
	case n < 0:
		return "?"
	default:
		return fmt.Sprintf("%d", n)
	}
}

// TokenBreakdown formats the exact counters that contribute to a token total.
func TokenBreakdown(tokens usage.Tokens) string {
	if tokens.Empty() {
		return ""
	}
	parts := []string{fmt.Sprintf("in %d", tokens.Input), fmt.Sprintf("out %d", tokens.Output)}
	if tokens.Reasoning != 0 {
		parts = append(parts, fmt.Sprintf("reasoning %d", tokens.Reasoning))
	}
	if tokens.CacheRead != 0 {
		parts = append(parts, fmt.Sprintf("cache read %d", tokens.CacheRead))
	}
	if tokens.CacheWrite != 0 {
		parts = append(parts, fmt.Sprintf("cache write %d", tokens.CacheWrite))
	}
	return strings.Join(parts, " · ")
}

// TokenReadWrite formats exact read and write token totals.
func TokenReadWrite(tokens usage.Tokens) string {
	return fmt.Sprintf("Read %d · Write %d", tokens.Read(), tokens.Written())
}

// TokenRate formats the generation rate when the provider recorded timings.
func TokenRate(rate float64) string {
	if rate <= 0 {
		return "— tok/s"
	}
	return fmt.Sprintf("%.1f tok/s", rate)
}

func trim(v float64, decimals int) string {
	power := math.Pow(10, float64(decimals))
	rounded := math.Round(v*power) / power
	if rounded == math.Trunc(rounded) {
		return fmt.Sprintf("%.0f", rounded)
	}
	return fmt.Sprintf("%.*f", decimals, rounded)
}

// Percent formats a percentage without decimals.
func Percent(p float64) string {
	if p < 0 {
		return "—"
	}
	if p > 999 {
		return "999%+"
	}
	return fmt.Sprintf("%.0f%%", p)
}

// Duration formats a duration as a compact countdown.
func Duration(d time.Duration) string {
	if d <= 0 {
		return "now"
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	days := int(d / (24 * time.Hour))
	if days > 0 {
		hours := int((d % (24 * time.Hour)) / time.Hour)
		return fmt.Sprintf("%dd %02dh", days, hours)
	}
	hours := int(d / time.Hour)
	minutes := int((d % time.Hour) / time.Minute)
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

// ResetIn formats time remaining until a reset.
func ResetIn(reset *time.Time, now time.Time) string {
	if reset == nil {
		return "no reset"
	}
	return Duration(reset.Sub(now))
}

// Ago formats how long ago an event happened.
func Ago(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return "just now"
	}
	return Duration(d) + " ago"
}

// WindowValue formats the primary value of a window.
func WindowValue(w usage.Window) string {
	if w.Unit == "percent" {
		return Percent(w.Percent)
	}
	if w.Unit == "requests" {
		return fmt.Sprintf("%d req", int64(w.Used))
	}
	if w.Limit > 0 {
		return Percent(w.Percent)
	}
	return Tokens(int64(w.Used)) + " tok"
}

// WindowDetail formats the secondary value of a window.
func WindowDetail(w usage.Window, now time.Time) string {
	if w.ResetsAt != nil {
		return ResetIn(w.ResetsAt, now)
	}
	if w.Unit == "tokens" && w.Limit > 0 {
		return Tokens(int64(w.Used)) + " tok"
	}
	switch w.ID {
	case "session":
		return "rolling 5h"
	case "weekly":
		return "rolling 7d"
	case "daily":
		return "today"
	default:
		return "no reset"
	}
}

// Gauge builds a fixed-width progress bar. An unknown percentage renders an
// empty track. A partial trailing cell is used when possible.
func Gauge(percent float64, width int) (filled, empty string) {
	if width <= 0 {
		return "", ""
	}
	if percent < 0 {
		return "", strings.Repeat("░", width)
	}
	if percent > 100 {
		percent = 100
	}
	exact := percent / 100 * float64(width)
	full := int(math.Floor(exact))
	partial := exact - float64(full)
	blocks := []rune("▏▎▍▌▋▊▉█")
	bar := strings.Repeat("█", full)
	if full < width && partial >= 0.0625 {
		bar += string(blocks[int(math.Round(partial*8))-1])
		full++
	}
	return bar, strings.Repeat("░", max(0, width-full))
}

// Truncate shortens a styled string to width, preserving ANSI sequences.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, "…")
}

// PadRight pads a styled string with spaces to width.
func PadRight(s string, width int) string {
	if width <= 0 {
		return ""
	}
	visible := ansi.StringWidth(s)
	if visible >= width {
		return Truncate(s, width)
	}
	return s + strings.Repeat(" ", width-visible)
}

// PadLeft pads a styled string with spaces to width.
func PadLeft(s string, width int) string {
	if width <= 0 {
		return ""
	}
	visible := ansi.StringWidth(s)
	if visible >= width {
		return Truncate(s, width)
	}
	return strings.Repeat(" ", width-visible) + s
}

// JoinBetween renders left and right at the edges of a fixed width.
func JoinBetween(left, right string, width int) string {
	lw := ansi.StringWidth(left)
	rw := ansi.StringWidth(right)
	if lw+rw >= width {
		return Truncate(left, width-rw-1) + " " + right
	}
	return left + strings.Repeat(" ", width-lw-rw) + right
}

// Plural returns the singular or plural label for n.
func Plural(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

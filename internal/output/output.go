// Package output renders reports outside the interactive dashboard.
package output

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/themakunga/agent-overseer/internal/format"
	"github.com/themakunga/agent-overseer/internal/usage"
)

// Text renders a plain-text report.
func Text(reports []usage.Report, now time.Time) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "AGENT OVERSEER  %s\n", now.Format("2006-01-02 15:04:05"))
	builder.WriteString(strings.Repeat("─", 72))
	builder.WriteString("\n")
	for _, report := range reports {
		fmt.Fprintf(&builder, "%s (%s)", strings.ToUpper(report.Name), report.Vendor)
		if report.Plan != "" {
			fmt.Fprintf(&builder, " · %s", report.Plan)
		}
		fmt.Fprintf(&builder, "  [%s]\n", status(report))
		_, hasTotal := report.Window("all_time")
		for _, window := range report.Windows {
			if hasTotal {
				fmt.Fprintf(&builder, "  %-8s %s tokens  %s", window.Label, format.Tokens(window.Tokens.Total()), format.TokenReadWrite(window.Tokens))
				if summary := format.TokenBreakdown(window.Tokens); summary != "" {
					fmt.Fprintf(&builder, "  %s", summary)
				}
				builder.WriteByte('\n')
				continue
			}
			fmt.Fprintf(&builder, "  %-3s %-8s %8s  %-12s %s\n",
				window.Label,
				window.Name,
				format.WindowValue(window),
				format.WindowDetail(window, now),
				tokenSummary(window.Tokens),
			)
		}
		if report.ID == "opencode" {
			for _, model := range report.Models {
				fmt.Fprintf(&builder, "  %s/%s  %s  ·  %s  ·  %d req\n", model.Provider, model.Model,
					format.TokenReadWrite(model.Tokens), format.TokenRate(model.TokensPerSecond), model.Requests)
			}
		}
		var local []string
		if !hasTotal {
			if !report.SessionTokens.Empty() {
				local = append(local, "5h "+tokenSummary(report.SessionTokens))
			}
			if !report.WeeklyTokens.Empty() {
				local = append(local, "7d "+tokenSummary(report.WeeklyTokens))
			}
		}
		if len(local) > 0 {
			fmt.Fprintf(&builder, "  local %s\n", strings.Join(local, " | "))
		}
		if report.Error != "" {
			fmt.Fprintf(&builder, "  error: %s\n", report.Error)
		}
		if report.Note != "" {
			fmt.Fprintf(&builder, "  note: %s\n", report.Note)
		}
		builder.WriteString("\n")
	}
	return strings.TrimRight(builder.String(), "\n")
}

// JSON renders reports as indented JSON.
func JSON(reports []usage.Report) ([]byte, error) {
	data, err := json.MarshalIndent(reports, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode reports: %w", err)
	}
	return data, nil
}

func tokenSummary(tokens usage.Tokens) string {
	if tokens.Empty() {
		return ""
	}
	parts := []string{"in " + format.Tokens(tokens.Input), "out " + format.Tokens(tokens.Output)}
	if tokens.Reasoning > 0 {
		parts = append(parts, "reasoning "+format.Tokens(tokens.Reasoning))
	}
	if tokens.CacheRead > 0 {
		parts = append(parts, "cache "+format.Tokens(tokens.CacheRead))
	}
	return strings.Join(parts, " · ")
}

func status(report usage.Report) string {
	if report.Error != "" && !report.HasUsage() {
		return "error"
	}
	if report.Stale {
		return "stale"
	}
	switch report.Status {
	case usage.StatusLive:
		return "live"
	case usage.StatusPartial:
		return "local"
	case usage.StatusNoData:
		return "no data"
	case usage.StatusError:
		return "error"
	default:
		return string(report.Status)
	}
}

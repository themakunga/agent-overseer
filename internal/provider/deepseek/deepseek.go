// Package deepseek reads token usage recorded by DeepSeek Harness (dsh).
package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

// Provider reads the local session projection cache.
type Provider struct{ home string }

func New(home string) *Provider { return &Provider{home: home} }

func (p *Provider) ID() string   { return "deepseek" }
func (p *Provider) Name() string { return "DeepSeek" }

func (p *Provider) Fetch(ctx context.Context) (usage.Report, error) {
	report := usage.Report{
		ID: p.ID(), Name: p.Name(), Vendor: "DeepSeek",
		Status: usage.StatusNoData, UpdatedAt: time.Now(),
	}
	if p.home == "" {
		return report, nil
	}
	dir := filepath.Join(p.home, "storages", "session_projcache", "sessions")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return report, nil
	}
	if err != nil {
		report.Status = usage.StatusError
		return report, err
	}

	var total usage.Tokens
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			report.Status = usage.StatusError
			return report, err
		}
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		tokens, err := readProjection(filepath.Join(dir, entry.Name()))
		if err != nil {
			report.Status = usage.StatusError
			return report, err
		}
		total.Add(tokens)
	}
	if total.Empty() {
		return report, nil
	}
	report.Status = usage.StatusPartial
	report.Source = "DeepSeek Harness session cache"
	report.Note = "Totals cover cached sessions."
	report.Windows = []usage.Window{{
		ID: "all_time", Label: "All time", Name: "Total", Unit: "tokens",
		Used: float64(total.Total()), Percent: -1, Tokens: total, Source: "local",
	}}
	return report, nil
}

type tokenTotals struct {
	Input      int64 `json:"uncachedInputTokens"`
	Output     int64 `json:"outputTokens"`
	CacheRead  int64 `json:"cacheReadTokens"`
	CacheWrite int64 `json:"cacheWriteTokens"`
}

type usageState struct {
	Totals *tokenTotals `json:"totals"`
}

type projectionRows struct {
	TokenUsage struct {
		usageState
		Value usageState `json:"val"`
	} `json:"tokenUsage"`
}

func readProjection(path string) (usage.Tokens, error) {
	data, err := os.ReadFile(path) //nolint:gosec // Only regular JSON files in the configured session cache are read.
	if errors.Is(err, os.ErrNotExist) {
		return usage.Tokens{}, nil
	}
	if err != nil {
		return usage.Tokens{}, err
	}
	var projection struct {
		Rows   projectionRows `json:"rows"`
		Record struct {
			Rows projectionRows `json:"rows"`
		} `json:"record"`
	}
	if json.Unmarshal(data, &projection) != nil {
		return usage.Tokens{}, nil //nolint:nilerr // Malformed cache entries do not represent readable sessions.
	}
	totals := projection.Record.Rows.TokenUsage.Value.Totals
	if totals == nil {
		totals = projection.Rows.TokenUsage.Totals
	}
	if totals == nil || totals.Input < 0 || totals.Output < 0 || totals.CacheRead < 0 || totals.CacheWrite < 0 {
		return usage.Tokens{}, nil
	}
	return usage.Tokens{Input: totals.Input, Output: totals.Output, CacheRead: totals.CacheRead, CacheWrite: totals.CacheWrite}, nil
}

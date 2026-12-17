// Package collector runs the configured usage providers concurrently.
package collector

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

// Provider is implemented by every usage source.
type Provider interface {
	ID() string
	Name() string
	Fetch(context.Context) (usage.Report, error)
}

// Collector gathers reports from all providers.
type Collector struct {
	providers []Provider
	timeout   time.Duration
}

// New returns a collector for the given providers.
func New(providers ...Provider) *Collector {
	return &Collector{
		providers: providers,
		timeout:   20 * time.Second,
	}
}

// Collect fetches every provider in parallel and preserves the configured
// order. Providers without session or quota data are omitted. A failing
// provider produces a report carrying the error.
func (c *Collector) Collect(ctx context.Context) []usage.Report {
	reports := make([]usage.Report, len(c.providers))
	var wg sync.WaitGroup

	for index, provider := range c.providers {
		wg.Add(1)
		go func(index int, provider Provider) {
			defer wg.Done()
			reports[index] = c.fetch(ctx, provider)
		}(index, provider)
	}
	wg.Wait()
	return slices.DeleteFunc(reports, func(report usage.Report) bool {
		return report.Status == usage.StatusNoData
	})
}

func (c *Collector) fetch(ctx context.Context, provider Provider) usage.Report {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	report, err := provider.Fetch(ctx)
	if report.ID == "" {
		report.ID = provider.ID()
	}
	if report.Name == "" {
		report.Name = provider.Name()
	}
	if report.UpdatedAt.IsZero() {
		report.UpdatedAt = time.Now()
	}
	if err != nil {
		if report.Error == "" {
			report.Error = err.Error()
		}
		if report.Status == "" || report.Status == usage.StatusLive {
			report.Status = usage.StatusError
		}
	}
	return report
}

// String describes a provider for diagnostics.
func String(provider Provider) string {
	return fmt.Sprintf("%s (%s)", provider.Name(), provider.ID())
}

package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // register the pure Go SQLite driver

	"github.com/themakunga/agent-overseer/internal/usage"
)

const (
	sessionWindow = 5 * time.Hour
	weeklyWindow  = 7 * 24 * time.Hour
)

// Options configures the OpenCode provider.
type Options struct {
	Database           string
	FreeOnly           bool
	SessionBudget      int64
	WeeklyBudget       int64
	DailyRequestBudget int64
	Now                func() time.Time
}

// Provider reads token accounting from the OpenCode SQLite database.
type Provider struct {
	database           string
	freeOnly           bool
	sessionBudget      int64
	weeklyBudget       int64
	dailyRequestBudget int64
	now                func() time.Time
}

// New returns an OpenCode provider.
func New(opts Options) *Provider {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Provider{
		database:           opts.Database,
		freeOnly:           opts.FreeOnly,
		sessionBudget:      opts.SessionBudget,
		weeklyBudget:       opts.WeeklyBudget,
		dailyRequestBudget: opts.DailyRequestBudget,
		now:                opts.Now,
	}
}

// ID returns the stable provider identifier.
func (p *Provider) ID() string { return "opencode" }

// Name returns the display name.
func (p *Provider) Name() string { return "OpenCode" }

// Fetch collects free-model usage.
func (p *Provider) Fetch(ctx context.Context) (usage.Report, error) {
	now := p.now()
	report := usage.Report{
		ID:        p.ID(),
		Name:      p.Name(),
		Vendor:    "OpenCode",
		UpdatedAt: now,
		Note:      "Free = zero-cost turns recorded by OpenCode.",
	}
	if p.database == "" {
		report.Status = usage.StatusError
		report.Error = "OpenCode database is not configured"
		return report, errors.New("opencode database is not configured")
	}
	if _, err := os.Stat(p.database); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			report.Status = usage.StatusNoData
			report.Error = "OpenCode database not found at " + p.database
			return report, nil
		}
		report.Status = usage.StatusError
		report.Error = "OpenCode database: " + err.Error()
		return report, nil
	}

	stats, err := p.read(ctx, now)
	if err != nil {
		report.Status = usage.StatusError
		report.Error = err.Error()
		return report, err
	}

	report.Models = stats.models()
	report.Plan = "free models"
	report.Source = "local OpenCode database"
	report.Windows = stats.windows(p.sessionBudget, p.weeklyBudget, p.dailyRequestBudget)
	report.SessionTokens = stats.session
	report.WeeklyTokens = stats.weekly
	report.SessionRequests = stats.sessionRequests
	report.WeeklyRequests = stats.weeklyRequests
	if stats.weekly.Empty() && stats.session.Empty() {
		report.Status = usage.StatusNoData
	} else {
		report.Status = usage.StatusPartial
	}
	report.Note = stats.note(p.freeOnly)
	return report, nil
}

type stats struct {
	session         usage.Tokens
	weekly          usage.Tokens
	sessionRequests int
	weeklyRequests  int
	todayRequests   int
	byModel         map[string]*modelStat
	paidSkipped     int
}

type modelStat struct {
	provider string
	model    string
	requests int
	tokens   usage.Tokens
	cost     float64
	lastUsed time.Time
}

func (p *Provider) read(ctx context.Context, now time.Time) (stats, error) {
	result := stats{byModel: make(map[string]*modelStat)}
	db, err := openReadOnly(p.database)
	if err != nil {
		return result, err
	}
	defer func() {
		_ = db.Close()
	}()

	cutoff := now.Add(-weeklyWindow).UnixMilli()
	rows, err := db.QueryContext(ctx, `
		SELECT time_created, data
		FROM session_message
		WHERE type = 'assistant' AND time_created >= ?
		ORDER BY time_created ASC`, cutoff)
	if err != nil {
		return result, fmt.Errorf("query OpenCode database: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	sessionCutoff := now.Add(-sessionWindow)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for rows.Next() {
		var createdMS int64
		var raw string
		if err := rows.Scan(&createdMS, &raw); err != nil {
			return result, fmt.Errorf("scan OpenCode message: %w", err)
		}
		var message messageData
		if err := json.Unmarshal([]byte(raw), &message); err != nil {
			continue
		}
		if message.Tokens == nil {
			continue
		}
		at := time.UnixMilli(createdMS)
		tokens := usage.Tokens{
			Input:      message.Tokens.Input,
			Output:     message.Tokens.Output,
			Reasoning:  message.Tokens.Reasoning,
			CacheRead:  message.Tokens.Cache.Read,
			CacheWrite: message.Tokens.Cache.Write,
		}
		cost := 0.0
		if message.Cost != nil {
			cost = *message.Cost
		}
		if !p.include(messageModel{
			ID:         message.Model.ID,
			ProviderID: message.Model.ProviderID,
		}, cost) {
			result.paidSkipped++
			continue
		}

		result.weekly.Add(tokens)
		result.weeklyRequests++
		if !at.Before(sessionCutoff) {
			result.session.Add(tokens)
			result.sessionRequests++
		}
		if !at.Before(today) {
			result.todayRequests++
		}

		key := message.Model.ProviderID + "/" + message.Model.ID
		entry := result.byModel[key]
		if entry == nil {
			entry = &modelStat{
				provider: message.Model.ProviderID,
				model:    message.Model.ID,
			}
			result.byModel[key] = entry
		}
		entry.requests++
		entry.tokens.Add(tokens)
		entry.cost += cost
		if at.After(entry.lastUsed) {
			entry.lastUsed = at
		}
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("iterate OpenCode messages: %w", err)
	}
	return result, nil
}

func openReadOnly(path string) (*sql.DB, error) {
	dsn := url.URL{
		Scheme:   "file",
		Path:     path,
		RawQuery: "mode=ro&_pragma=busy_timeout(5000)",
	}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open OpenCode database: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func (p *Provider) include(model messageModel, cost float64) bool {
	if !p.freeOnly {
		return true
	}
	if cost > 1e-9 {
		return false
	}
	provider := strings.ToLower(model.ProviderID)
	if provider == "opencode" || provider == "local" {
		return true
	}
	return strings.Contains(strings.ToLower(model.ID), "free")
}

type messageData struct {
	Model struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	} `json:"model"`
	Tokens *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Cost *float64 `json:"cost"`
	Time struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
}

// messageModel is the subset of the model descriptor used for filtering.
type messageModel struct {
	ID         string
	ProviderID string
}

func (s stats) windows(sessionBudget, weeklyBudget, dailyRequestBudget int64) []usage.Window {
	session := usage.Window{
		ID:       "session",
		Label:    "5h",
		Name:     "Session",
		Unit:     "tokens",
		Used:     float64(s.session.Total()),
		Percent:  -1,
		Tokens:   s.session,
		Requests: s.sessionRequests,
		Source:   "local",
	}
	weekly := usage.Window{
		ID:       "weekly",
		Label:    "7d",
		Name:     "Weekly",
		Unit:     "tokens",
		Used:     float64(s.weekly.Total()),
		Percent:  -1,
		Tokens:   s.weekly,
		Requests: s.weeklyRequests,
		Source:   "local",
	}
	if sessionBudget > 0 {
		session.Limit = float64(sessionBudget)
		session.Percent = float64(s.session.Total()) / float64(sessionBudget) * 100
	}
	if weeklyBudget > 0 {
		weekly.Limit = float64(weeklyBudget)
		weekly.Percent = float64(s.weekly.Total()) / float64(weeklyBudget) * 100
	}
	windows := []usage.Window{session, weekly}
	if dailyRequestBudget > 0 {
		percent := float64(s.todayRequests) / float64(dailyRequestBudget) * 100
		windows = append(windows, usage.Window{
			ID:       "daily",
			Label:    "1d",
			Name:     "Today",
			Unit:     "requests",
			Used:     float64(s.todayRequests),
			Limit:    float64(dailyRequestBudget),
			Percent:  percent,
			Requests: s.todayRequests,
			Source:   "local",
		})
	}
	return windows
}

func (s stats) models() []usage.ModelUsage {
	models := make([]usage.ModelUsage, 0, len(s.byModel))
	for _, entry := range s.byModel {
		models = append(models, usage.ModelUsage{
			Provider: entry.provider,
			Model:    entry.model,
			Requests: entry.requests,
			Tokens:   entry.tokens,
			Cost:     entry.cost,
			LastUsed: entry.lastUsed,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].Tokens.Total() > models[j].Tokens.Total()
	})
	return models
}

func (s stats) note(freeOnly bool) string {
	var parts []string
	if freeOnly {
		parts = append(parts, "Free = zero-cost turns recorded by OpenCode.")
	}
	parts = append(parts, fmt.Sprintf("%d request%s today across %d model%s.",
		s.todayRequests, pluralSuffix(s.todayRequests), len(s.byModel), pluralSuffix(len(s.byModel))))
	if freeOnly && s.paidSkipped > 0 {
		parts = append(parts, fmt.Sprintf("%d paid turn%s hidden.", s.paidSkipped, pluralSuffix(s.paidSkipped)))
	}
	parts = append(parts, "OpenCode does not publish a token cap for free models.")
	return strings.Join(parts, " ")
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

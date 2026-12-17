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
	"time"

	_ "modernc.org/sqlite" // register the pure Go SQLite driver

	"github.com/themakunga/agent-overseer/internal/usage"
)

const (
	sessionWindow = 5 * time.Hour
	weeklyWindow  = 7 * 24 * time.Hour
	localProvider = "local"
)

// Options configures the OpenCode provider.
type Options struct {
	Database string
	Now      func() time.Time
}

// Provider reads token accounting from the OpenCode SQLite database.
type Provider struct {
	database string
	now      func() time.Time
}

// New returns an OpenCode provider.
func New(opts Options) *Provider {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Provider{
		database: opts.Database,
		now:      opts.Now,
	}
}

// ID returns the stable provider identifier.
func (p *Provider) ID() string { return "opencode" }

// Name returns the display name.
func (p *Provider) Name() string { return "OpenCode" }

// Fetch collects usage recorded for the local OpenCode provider.
func (p *Provider) Fetch(ctx context.Context) (usage.Report, error) {
	now := p.now()
	stats := stats{byModel: configuredModels(ctx)}
	report := usage.Report{
		ID:        p.ID(),
		Name:      p.Name(),
		Vendor:    "OpenCode",
		Plan:      "local models",
		UpdatedAt: now,
	}
	if p.database == "" {
		report.Status = usage.StatusError
		report.Error = "OpenCode database is not configured"
		return report, errors.New("opencode database is not configured")
	}
	if _, err := os.Stat(p.database); err != nil {
		report.Models = stats.models()
		if errors.Is(err, os.ErrNotExist) {
			report.Status = usage.StatusNoData
			report.Error = "OpenCode database not found at " + p.database
			return report, nil
		}
		report.Status = usage.StatusError
		report.Error = "OpenCode database: " + err.Error()
		return report, nil
	}

	if err := p.read(ctx, now, &stats); err != nil {
		report.Status = usage.StatusError
		report.Error = err.Error()
		return report, err
	}

	report.Source = "local OpenCode database"
	report.Windows = []usage.Window{
		tokenWindow("all_time", "All time", "Total", stats.allTime, stats.allRequests),
		tokenWindow("weekly", "7d", "Weekly", stats.weekly, stats.weeklyRequests),
		tokenWindow("session", "5h", "Session", stats.session, stats.sessionRequests),
	}
	report.Models = stats.models()
	report.SessionTokens = stats.session
	report.WeeklyTokens = stats.weekly
	report.SessionRequests = stats.sessionRequests
	report.WeeklyRequests = stats.weeklyRequests
	if stats.allTime.Empty() {
		report.Status = usage.StatusNoData
	} else {
		report.Status = usage.StatusPartial
	}
	report.Note = fmt.Sprintf("%d recorded request%s.", stats.allRequests, pluralSuffix(stats.allRequests))
	return report, nil
}

type stats struct {
	allTime         usage.Tokens
	session         usage.Tokens
	weekly          usage.Tokens
	allRequests     int
	sessionRequests int
	weeklyRequests  int
	byModel         map[string]*modelStat
}

type modelStat struct {
	requests        int
	tokens          usage.Tokens
	streamedTokens  int64
	streamedMillis  int64
	cost            float64
	lastUsed        time.Time
}

func (p *Provider) read(ctx context.Context, now time.Time, result *stats) error {
	db, err := openReadOnly(p.database)
	if err != nil {
		return err
	}
	defer func() {
		_ = db.Close()
	}()

	rows, err := db.QueryContext(ctx, `
		SELECT time_created, data
		FROM session_message
		WHERE type = 'assistant'`)
	if err != nil {
		return fmt.Errorf("query OpenCode database: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	sessionCutoff := now.Add(-sessionWindow)
	weeklyCutoff := now.Add(-weeklyWindow)
	for rows.Next() {
		var createdMS int64
		var raw string
		if err := rows.Scan(&createdMS, &raw); err != nil {
			return fmt.Errorf("scan OpenCode message: %w", err)
		}
		var message messageData
		if err := json.Unmarshal([]byte(raw), &message); err != nil {
			continue
		}
		if message.Tokens == nil || message.Model.ProviderID != localProvider || message.Model.ID == "" {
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
		result.allTime.Add(tokens)
		result.allRequests++
		if !at.Before(weeklyCutoff) {
			result.weekly.Add(tokens)
			result.weeklyRequests++
		}
		if !at.Before(sessionCutoff) {
			result.session.Add(tokens)
			result.sessionRequests++
		}
		key := message.Model.ID
		entry := result.byModel[key]
		if entry == nil {
			entry = &modelStat{}
			result.byModel[key] = entry
		}
		entry.requests++
		entry.tokens.Add(tokens)
		generated := tokens.Output + tokens.Reasoning
		if generated > 0 && message.Time.FirstToken > 0 && message.Time.Streamed > message.Time.FirstToken {
			entry.streamedTokens += generated
			entry.streamedMillis += message.Time.Streamed - message.Time.FirstToken
		}
		entry.cost += cost
		if at.After(entry.lastUsed) {
			entry.lastUsed = at
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate OpenCode messages: %w", err)
	}
	return nil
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
		FirstToken int64 `json:"firstToken"`
		Streamed   int64 `json:"streamed"`
	} `json:"time"`
}

func tokenWindow(id, label, name string, tokens usage.Tokens, requests int) usage.Window {
	return usage.Window{
		ID:       id,
		Label:    label,
		Name:     name,
		Unit:     "tokens",
		Used:     float64(tokens.Total()),
		Percent:  -1,
		Tokens:   tokens,
		Requests: requests,
		Source:   "local",
	}
}

func (s stats) models() []usage.ModelUsage {
	models := make([]usage.ModelUsage, 0, len(s.byModel))
	for id, entry := range s.byModel {
		var rate float64
		if entry.streamedMillis > 0 {
			rate = float64(entry.streamedTokens) * 1000 / float64(entry.streamedMillis)
		}
		models = append(models, usage.ModelUsage{
			Provider:        localProvider,
			Model:           id,
			Requests:        entry.requests,
			Tokens:          entry.tokens,
			TokensPerSecond: rate,
			Cost:            entry.cost,
			LastUsed:        entry.lastUsed,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		left, right := models[i].Tokens.Total(), models[j].Tokens.Total()
		if left == right {
			return models[i].Model < models[j].Model
		}
		return left > right
	})
	return models
}

func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

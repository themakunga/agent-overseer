package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

const (
	defaultQuotaURL = "https://cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota"
	sessionWindow   = 5 * time.Hour
	weeklyWindow    = 7 * 24 * time.Hour
	scanHorizon     = weeklyWindow + time.Hour
)

// Options configures the Gemini provider.
type Options struct {
	Home          string
	QuotaURL      string
	Client        *http.Client
	Now           func() time.Time
	SessionBudget int64
	WeeklyBudget  int64
}

// Provider reads Gemini CLI quota buckets and local session tokens.
type Provider struct {
	home          string
	quotaURL      string
	client        *http.Client
	now           func() time.Time
	sessionBudget int64
	weeklyBudget  int64

	mu    sync.Mutex
	files map[string]*fileState
}

// New returns a Gemini provider.
func New(opts Options) *Provider {
	if opts.QuotaURL == "" {
		opts.QuotaURL = defaultQuotaURL
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Provider{
		home:          opts.Home,
		quotaURL:      opts.QuotaURL,
		client:        opts.Client,
		now:           opts.Now,
		sessionBudget: opts.SessionBudget,
		weeklyBudget:  opts.WeeklyBudget,
		files:         make(map[string]*fileState),
	}
}

// ID returns the stable provider identifier.
func (p *Provider) ID() string { return "gemini" }

// Name returns the display name.
func (p *Provider) Name() string { return "Gemini" }

// Fetch collects quota and local session data.
func (p *Provider) Fetch(ctx context.Context) (usage.Report, error) {
	now := p.now()
	report := usage.Report{
		ID:        p.ID(),
		Name:      p.Name(),
		Vendor:    "Google",
		UpdatedAt: now,
	}
	if p.home == "" {
		report.Status = usage.StatusError
		report.Error = "Gemini home is not configured"
		return report, errors.New("gemini home is not configured")
	}

	local, scanErr := p.scan(now)
	quota, quotaErr := p.fetchQuota(ctx, now)
	report.Models = local.models()
	report.Windows = buildWindows(now, local, quota, p.sessionBudget, p.weeklyBudget)
	report.SessionTokens = local.session
	report.WeeklyTokens = local.weekly
	report.SessionRequests = local.sessionRequests
	report.WeeklyRequests = local.weeklyRequests

	switch {
	case quota != nil:
		report.Status = usage.StatusLive
		report.Source = "Cloud Code quota + local sessions"
		report.Plan = quota.Plan
	case !local.weekly.Empty() || !local.session.Empty():
		report.Status = usage.StatusPartial
		report.Source = "local sessions"
	case scanErr != nil:
		report.Status = usage.StatusError
	default:
		report.Status = usage.StatusNoData
	}
	if scanErr != nil {
		report.Error = "local sessions: " + scanErr.Error()
	}
	report.Note = geminiNote(quota, quotaErr, scanErr, local, p.home)
	return report, nil
}

func buildWindows(now time.Time, local sessionStats, quota *quotaData, sessionBudget, weeklyBudget int64) []usage.Window {
	if quota != nil && len(quota.Windows) > 0 {
		windows := append([]usage.Window(nil), quota.Windows...)
		// Keep local session accounting in the detail data even when the
		// primary display uses per-model daily quotas.
		for index := range windows {
			if index == 0 {
				windows[index].Tokens = local.session
				windows[index].Requests = local.sessionRequests
			}
		}
		if len(windows) == 1 {
			windows = append(windows, localWindow("weekly", "7d", "Weekly", local.weekly, local.weeklyRequests, weeklyBudget))
		}
		return windows
	}
	return []usage.Window{
		localWindow("session", "5h", "Session", local.session, local.sessionRequests, sessionBudget),
		localWindow("weekly", "7d", "Weekly", local.weekly, local.weeklyRequests, weeklyBudget),
	}
}

func localWindow(id, label, name string, tokens usage.Tokens, requests int, budget int64) usage.Window {
	window := usage.Window{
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
	if budget > 0 {
		window.Limit = float64(budget)
		window.Percent = float64(tokens.Total()) / float64(budget) * 100
	}
	return window
}

func geminiNote(quota *quotaData, quotaErr, scanErr error, local sessionStats, home string) string {
	var notes []string
	if quota != nil {
		notes = append(notes, "Gemini exposes per-model daily quotas; 5h and 7d token totals are in the detail view.")
	}
	if quota == nil && quotaErr != nil {
		notes = append(notes, "OAuth quota unavailable ("+shortError(quotaErr)+").")
	}
	if local.weekly.Empty() && local.session.Empty() {
		notes = append(notes, "No Gemini CLI sessions under "+filepath.Join(home, "tmp")+".")
	}
	if scanErr != nil {
		notes = append(notes, "Session scan failed: "+shortError(scanErr)+".")
	}
	return strings.Join(notes, " ")
}

type quotaData struct {
	Plan    string
	Windows []usage.Window
}

type quotaResponse struct {
	Buckets []struct {
		ModelID           string  `json:"modelId"`
		RemainingFraction float64 `json:"remainingFraction"`
		ResetTime         string  `json:"resetTime"`
	} `json:"buckets"`
}

type oauthCredentials struct {
	AccessToken string `json:"access_token"`
	ExpiryDate  int64  `json:"expiry_date"`
}

func (p *Provider) fetchQuota(ctx context.Context, now time.Time) (*quotaData, error) {
	path := filepath.Join(p.home, "oauth_creds.json")
	data, err := os.ReadFile(path) //nolint:gosec // configured home directory
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("no Gemini OAuth credentials; run the Gemini CLI login")
		}
		return nil, fmt.Errorf("read Gemini credentials: %w", err)
	}
	var creds oauthCredentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("decode Gemini credentials: %w", err)
	}
	if creds.AccessToken == "" {
		return nil, errors.New("gemini credentials do not contain an access token")
	}

	body := bytes.NewReader([]byte(`{}`))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.quotaURL, body)
	if err != nil {
		return nil, fmt.Errorf("build Gemini quota request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+creds.AccessToken)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "agent-overseer")

	response, err := p.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request Gemini quota: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()
	if response.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return nil, fmt.Errorf("quota endpoint returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(payload)))
	}

	var payload quotaResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode Gemini quota response: %w", err)
	}
	if len(payload.Buckets) == 0 {
		return nil, errors.New("gemini quota response had no buckets")
	}

	type tierState struct {
		remaining float64
		reset     time.Time
		model     string
	}
	tiers := make(map[string]tierState)
	for _, bucket := range payload.Buckets {
		if bucket.ModelID == "" {
			continue
		}
		tier := modelTier(bucket.ModelID)
		current, ok := tiers[tier]
		if !ok || bucket.RemainingFraction < current.remaining {
			tiers[tier] = tierState{
				remaining: bucket.RemainingFraction,
				reset:     parseTime(bucket.ResetTime),
				model:     bucket.ModelID,
			}
		}
	}
	order := []string{"Pro", "Flash", "Flash Lite", "Other"}
	windows := make([]usage.Window, 0, len(tiers))
	for _, tier := range order {
		state, ok := tiers[tier]
		if !ok {
			continue
		}
		percent := (1 - state.remaining) * 100
		if percent < 0 {
			percent = 0
		}
		window := usage.Window{
			ID:      "tier-" + strings.ToLower(strings.ReplaceAll(tier, " ", "-")),
			Label:   "1d",
			Name:    tier,
			Unit:    "percent",
			Used:    percent,
			Limit:   100,
			Percent: percent,
			Source:  state.model,
		}
		if !state.reset.IsZero() && state.reset.After(now) {
			reset := state.reset
			window.ResetsAt = &reset
		}
		windows = append(windows, window)
	}
	if len(windows) == 0 {
		return nil, errors.New("gemini quota response had no usable model buckets")
	}
	return &quotaData{Plan: "Code Assist", Windows: windows}, nil
}

func modelTier(model string) string {
	lower := strings.ToLower(model)
	switch {
	case strings.Contains(lower, "pro"):
		return "Pro"
	case strings.Contains(lower, "flash-lite"):
		return "Flash Lite"
	case strings.Contains(lower, "flash"):
		return "Flash"
	default:
		return "Other"
	}
}

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func shortError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	if len(text) > 120 {
		text = text[:117] + "..."
	}
	return text
}

type sessionStats struct {
	session         usage.Tokens
	weekly          usage.Tokens
	sessionRequests int
	weeklyRequests  int
	byModel         map[string]*modelStat
}

type modelStat struct {
	requests int
	tokens   usage.Tokens
	lastUsed time.Time
}

type sessionEvent struct {
	At     time.Time
	Model  string
	Tokens usage.Tokens
}

type fileState struct {
	size    int64
	modTime time.Time
	events  []sessionEvent
}

type chatFile struct {
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
	Timestamp string        `json:"timestamp"`
	Type      string        `json:"type"`
	Model     string        `json:"model"`
	Tokens    *geminiTokens `json:"tokens"`
}

type geminiTokens struct {
	Input    int64 `json:"input"`
	Output   int64 `json:"output"`
	Cached   int64 `json:"cached"`
	Thoughts int64 `json:"thoughts"`
	Tool     int64 `json:"tool"`
	Total    int64 `json:"total"`
}

func (p *Provider) scan(now time.Time) (sessionStats, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := sessionStats{byModel: make(map[string]*modelStat)}
	cutoff := now.Add(-scanHorizon)
	roots := []string{filepath.Join(p.home, "tmp"), filepath.Join(p.home, "history")}

	files := make([]string, 0, len(p.files))
	for _, root := range roots {
		walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			extension := strings.ToLower(filepath.Ext(entry.Name()))
			if extension != ".json" && extension != ".jsonl" {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return nil
			}
			if info.ModTime().Before(cutoff) {
				return nil
			}
			files = append(files, path)
			return nil
		})
		if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
			return stats, walkErr
		}
	}
	sort.Strings(files)

	seen := make(map[string]struct{}, len(files))
	for _, path := range files {
		seen[path] = struct{}{}
		if err := p.readFile(path, cutoff); err != nil {
			continue
		}
	}
	for path := range p.files {
		if _, ok := seen[path]; !ok {
			delete(p.files, path)
		}
	}

	sessionCutoff := now.Add(-sessionWindow)
	weeklyCutoff := now.Add(-weeklyWindow)
	for _, state := range p.files {
		for _, event := range state.events {
			if event.At.Before(weeklyCutoff) {
				continue
			}
			stats.weekly.Add(event.Tokens)
			stats.weeklyRequests++
			if !event.At.Before(sessionCutoff) {
				stats.session.Add(event.Tokens)
				stats.sessionRequests++
			}
			model := event.Model
			if model == "" {
				model = "unknown"
			}
			entry := stats.byModel[model]
			if entry == nil {
				entry = &modelStat{}
				stats.byModel[model] = entry
			}
			entry.requests++
			entry.tokens.Add(event.Tokens)
			if event.At.After(entry.lastUsed) {
				entry.lastUsed = event.At
			}
		}
	}
	return stats, nil
}

func (p *Provider) readFile(path string, cutoff time.Time) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat Gemini session: %w", err)
	}
	state := p.files[path]
	if state == nil {
		state = &fileState{}
		p.files[path] = state
	}
	if info.Size() == state.size && info.ModTime().Equal(state.modTime) {
		return nil
	}

	data, err := os.ReadFile(path) //nolint:gosec // discovered beneath the configured home
	if err != nil {
		return fmt.Errorf("read Gemini session: %w", err)
	}
	state.size = info.Size()
	state.modTime = info.ModTime()
	state.events = parseSession(data, filepath.Ext(path), info.ModTime())
	state.events = pruneEvents(state.events, cutoff)
	return nil
}

func parseSession(data []byte, extension string, fallback time.Time) []sessionEvent {
	if strings.EqualFold(extension, ".jsonl") {
		var events []sessionEvent
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 || line[0] != '{' {
				continue
			}
			var message chatMessage
			if err := json.Unmarshal(line, &message); err != nil {
				continue
			}
			events = append(events, messageEvents(message, fallback)...)
		}
		return events
	}

	var chat chatFile
	if err := json.Unmarshal(data, &chat); err == nil && len(chat.Messages) > 0 {
		return messagesEvents(chat.Messages, fallback)
	}
	var messages []chatMessage
	if err := json.Unmarshal(data, &messages); err == nil {
		return messagesEvents(messages, fallback)
	}
	return nil
}

func messagesEvents(messages []chatMessage, fallback time.Time) []sessionEvent {
	events := make([]sessionEvent, 0, len(messages))
	for _, message := range messages {
		events = append(events, messageEvents(message, fallback)...)
	}
	return events
}

func messageEvents(message chatMessage, fallback time.Time) []sessionEvent {
	if message.Tokens == nil || (message.Tokens.Total == 0 && message.Tokens.Input == 0 && message.Tokens.Output == 0) {
		return nil
	}
	at := parseTime(message.Timestamp)
	if at.IsZero() {
		at = fallback
	}
	output := message.Tokens.Output
	if message.Tokens.Total == 0 {
		output += message.Tokens.Tool
	} else {
		components := message.Tokens.Input + message.Tokens.Output + message.Tokens.Thoughts + message.Tokens.Cached
		if message.Tokens.Total > components {
			output += message.Tokens.Total - components
		}
	}
	return []sessionEvent{{
		At:    at,
		Model: message.Model,
		Tokens: usage.Tokens{
			Input:     message.Tokens.Input,
			Output:    output,
			Reasoning: message.Tokens.Thoughts,
			CacheRead: message.Tokens.Cached,
		},
	}}
}

func pruneEvents(events []sessionEvent, cutoff time.Time) []sessionEvent {
	kept := events[:0]
	for _, event := range events {
		if !event.At.Before(cutoff) {
			kept = append(kept, event)
		}
	}
	return kept
}

func (s sessionStats) models() []usage.ModelUsage {
	models := make([]usage.ModelUsage, 0, len(s.byModel))
	for model, stat := range s.byModel {
		models = append(models, usage.ModelUsage{
			Model:    model,
			Requests: stat.requests,
			Tokens:   stat.tokens,
			LastUsed: stat.lastUsed,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].Tokens.Total() > models[j].Tokens.Total()
	})
	return models
}

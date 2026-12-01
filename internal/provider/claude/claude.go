package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

const (
	defaultUsageURL = "https://api.anthropic.com/api/oauth/usage"
	sessionWindow   = 5 * time.Hour
	weeklyWindow    = 7 * 24 * time.Hour
	scanHorizon     = weeklyWindow + time.Hour
)

// Options configures the Claude Code provider.
type Options struct {
	Dir           string
	UsageURL      string
	Client        *http.Client
	Now           func() time.Time
	UseKeychain   bool
	CacheTTL      time.Duration
	SessionBudget int64
	WeeklyBudget  int64
	ExecCommand   func(context.Context, string, ...string) ([]byte, error)
}

// Provider reads Claude Code quota data and local transcript tokens.
type Provider struct {
	dir           string
	usageURL      string
	client        *http.Client
	now           func() time.Time
	useKeychain   bool
	cacheTTL      time.Duration
	sessionBudget int64
	weeklyBudget  int64
	execCommand   func(context.Context, string, ...string) ([]byte, error)

	mu          sync.Mutex
	files       map[string]*fileState
	lastQuota   *quotaData
	lastQuotaAt time.Time
}

// New returns a Claude Code provider.
func New(opts Options) *Provider {
	if opts.UsageURL == "" {
		opts.UsageURL = defaultUsageURL
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CacheTTL <= 0 {
		opts.CacheTTL = 2 * time.Minute
	}
	if opts.ExecCommand == nil {
		opts.ExecCommand = runCommand
	}
	return &Provider{
		dir:           opts.Dir,
		usageURL:      opts.UsageURL,
		client:        opts.Client,
		now:           opts.Now,
		useKeychain:   opts.UseKeychain,
		cacheTTL:      opts.CacheTTL,
		sessionBudget: opts.SessionBudget,
		weeklyBudget:  opts.WeeklyBudget,
		execCommand:   opts.ExecCommand,
		files:         make(map[string]*fileState),
	}
}

// ID returns the stable provider identifier.
func (p *Provider) ID() string { return "claude" }

// Name returns the display name.
func (p *Provider) Name() string { return "Claude" }

// Fetch collects Claude quota and transcript data.
func (p *Provider) Fetch(ctx context.Context) (usage.Report, error) {
	now := p.now()
	report := usage.Report{
		ID:        p.ID(),
		Name:      p.Name(),
		Vendor:    "Anthropic",
		UpdatedAt: now,
	}
	if p.dir == "" {
		report.Status = usage.StatusError
		report.Error = "Claude config directory is not configured"
		return report, errors.New("claude config directory is not configured")
	}

	local, scanErr := p.scan(now)
	quota, quotaErr, cached := p.fetchQuota(ctx, now)
	report.Windows = buildWindows(now, local, quota, p.sessionBudget, p.weeklyBudget)
	report.Models = local.models()
	report.SessionTokens = local.session
	report.WeeklyTokens = local.weekly
	report.SessionRequests = local.sessionRequests
	report.WeeklyRequests = local.weeklyRequests

	switch {
	case quota != nil && !cached:
		report.Status = usage.StatusLive
		report.Source = "Anthropic OAuth usage + local projects"
	case quota != nil:
		report.Status = usage.StatusPartial
		report.Source = "cached Anthropic OAuth usage + local projects"
	case !local.session.Empty() || !local.weekly.Empty():
		report.Status = usage.StatusPartial
		report.Source = "local projects"
	case scanErr != nil:
		report.Status = usage.StatusError
	default:
		report.Status = usage.StatusNoData
	}
	if quota != nil && quota.Stale {
		report.Stale = true
	}
	if scanErr != nil {
		if report.Error != "" {
			report.Error += "; "
		}
		report.Error += "local projects: " + scanErr.Error()
	}
	report.Note = claudeNote(now, quota, quotaErr, scanErr, local, p.dir)
	return report, nil
}

func buildWindows(now time.Time, local transcriptStats, quota *quotaData, sessionBudget, weeklyBudget int64) []usage.Window {
	session := localWindow("session", "5h", "Session", local.session, local.sessionRequests, sessionBudget)
	weekly := localWindow("weekly", "7d", "Weekly", local.weekly, local.weeklyRequests, weeklyBudget)
	if quota != nil {
		if quota.FiveHour != nil {
			session = quotaWindow("session", "5h", "Session", quota.FiveHour, local.session, local.sessionRequests)
		}
		if quota.SevenDay != nil {
			weekly = quotaWindow("weekly", "7d", "Weekly", quota.SevenDay, local.weekly, local.weeklyRequests)
		}
	}
	return []usage.Window{session, weekly}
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

func quotaWindow(id, label, name string, quota *quotaLimit, tokens usage.Tokens, requests int) usage.Window {
	window := usage.Window{
		ID:       id,
		Label:    label,
		Name:     name,
		Unit:     "percent",
		Used:     quota.Utilization,
		Limit:    100,
		Percent:  quota.Utilization,
		Tokens:   tokens,
		Requests: requests,
		Source:   "quota",
		Stale:    quota.Stale,
	}
	if !quota.ResetsAt.IsZero() {
		reset := quota.ResetsAt
		window.ResetsAt = &reset
	}
	return window
}

func claudeNote(now time.Time, quota *quotaData, quotaErr, scanErr error, local transcriptStats, dir string) string {
	var notes []string
	switch {
	case quota != nil && quota.Stale:
		notes = append(notes, "Using cached Claude quota from "+ago(quota.At, now)+".")
	case quota == nil && quotaErr != nil:
		notes = append(notes, "Claude OAuth usage unavailable ("+shortError(quotaErr)+"); showing local token accounting.")
	}
	if local.weekly.Empty() && local.session.Empty() {
		notes = append(notes, "No Claude Code transcripts under "+filepath.Join(dir, "projects")+".")
	}
	if scanErr != nil {
		notes = append(notes, "Transcript scan failed: "+shortError(scanErr)+".")
	}
	return strings.Join(notes, " ")
}

type quotaData struct {
	At       time.Time
	FiveHour *quotaLimit
	SevenDay *quotaLimit
	Stale    bool
}

type quotaLimit struct {
	Utilization float64
	ResetsAt    time.Time
	Stale       bool
}

type usageResponse struct {
	FiveHour *struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    string  `json:"resets_at"`
	} `json:"five_hour"`
	SevenDay *struct {
		Utilization float64 `json:"utilization"`
		ResetsAt    string  `json:"resets_at"`
	} `json:"seven_day"`
}

func (p *Provider) fetchQuota(ctx context.Context, now time.Time) (*quotaData, error, bool) {
	p.mu.Lock()
	if p.lastQuota != nil && now.Sub(p.lastQuotaAt) < p.cacheTTL {
		cached := cloneQuota(p.lastQuota)
		p.mu.Unlock()
		return cached, nil, true
	}
	p.mu.Unlock()

	token, source, err := p.loadToken(ctx)
	if err != nil {
		return nil, err, false
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.usageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build Claude usage request: %w", err), false
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("anthropic-beta", "oauth-2025-04-20")
	request.Header.Set("User-Agent", "agent-overseer")

	response, err := p.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request Claude usage: %w", err), false
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		p.mu.Lock()
		cached := cloneQuota(p.lastQuota)
		p.mu.Unlock()
		if cached != nil && now.Sub(p.lastQuotaAt) < 15*time.Minute {
			cached.Stale = true
			return cached, fmt.Errorf("usage endpoint returned HTTP %d", response.StatusCode), true
		}
		return nil, fmt.Errorf("usage endpoint returned HTTP %d", response.StatusCode), false
	}

	var payload usageResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode Claude usage response: %w", err), false
	}

	quota := &quotaData{At: now}
	if payload.FiveHour != nil {
		quota.FiveHour = &quotaLimit{
			Utilization: payload.FiveHour.Utilization,
			ResetsAt:    parseTime(payload.FiveHour.ResetsAt),
		}
	}
	if payload.SevenDay != nil {
		quota.SevenDay = &quotaLimit{
			Utilization: payload.SevenDay.Utilization,
			ResetsAt:    parseTime(payload.SevenDay.ResetsAt),
		}
	}
	if quota.FiveHour == nil && quota.SevenDay == nil {
		return nil, fmt.Errorf("claude usage response did not include limit windows (%s)", source), false
	}

	p.mu.Lock()
	p.lastQuota = cloneQuota(quota)
	p.lastQuotaAt = now
	p.mu.Unlock()
	return quota, nil, false
}

func cloneQuota(quota *quotaData) *quotaData {
	if quota == nil {
		return nil
	}
	copy := *quota
	if quota.FiveHour != nil {
		window := *quota.FiveHour
		copy.FiveHour = &window
	}
	if quota.SevenDay != nil {
		window := *quota.SevenDay
		copy.SevenDay = &window
	}
	return &copy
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

type credentials struct {
	ClaudeAiOauth struct {
		AccessToken string `json:"accessToken"`
	} `json:"claudeAiOauth"`
	AccessToken string `json:"access_token"`
}

func (p *Provider) loadToken(ctx context.Context) (string, string, error) {
	if token := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"); token != "" {
		return token, "environment", nil
	}

	path := filepath.Join(p.dir, ".credentials.json")
	if data, err := os.ReadFile(path); err == nil { //nolint:gosec // configured config path
		var creds credentials
		if err := json.Unmarshal(data, &creds); err != nil {
			return "", "", fmt.Errorf("decode Claude credentials: %w", err)
		}
		if token := firstToken(creds); token != "" {
			return token, "credentials file", nil
		}
	}

	if !p.useKeychain || runtime.GOOS != "darwin" {
		return "", "", errors.New("no OAuth token found for Claude Code; enable use_keychain or set CLAUDE_CODE_OAUTH_TOKEN")
	}
	output, err := p.execCommand(ctx, "security", "find-generic-password", "-s", "Claude Code-credentials", "-w")
	if err != nil {
		return "", "", fmt.Errorf("read Claude credentials from macOS Keychain: %w", err)
	}
	var creds credentials
	if err := json.Unmarshal(bytes.TrimSpace(output), &creds); err != nil {
		return "", "", fmt.Errorf("decode Claude Keychain credentials: %w", err)
	}
	if token := firstToken(creds); token != "" {
		return token, "macOS Keychain", nil
	}
	return "", "", errors.New("claude Keychain item did not contain an access token")
}

func firstToken(creds credentials) string {
	if creds.ClaudeAiOauth.AccessToken != "" {
		return creds.ClaudeAiOauth.AccessToken
	}
	return creds.AccessToken
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output() //nolint:gosec // fixed command supplied by the caller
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

func ago(t, now time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "<1m ago"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	default:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	}
}

// transcriptStats is the local accounting derived from Claude transcripts.
type transcriptStats struct {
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

type transcriptEvent struct {
	At     time.Time
	ID     string
	Model  string
	Tokens usage.Tokens
}

type fileState struct {
	offset int64
	events []transcriptEvent
}

type transcriptLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens          int64 `json:"input_tokens"`
			OutputTokens         int64 `json:"output_tokens"`
			CacheCreationTokens  int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func (p *Provider) scan(now time.Time) (transcriptStats, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := transcriptStats{byModel: make(map[string]*modelStat)}
	projects := filepath.Join(p.dir, "projects")
	cutoff := now.Add(-scanHorizon)

	files := make([]string, 0, len(p.files))
	walkErr := filepath.WalkDir(projects, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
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
	seenMessages := make(map[string]struct{})
	for _, state := range p.files {
		for _, event := range state.events {
			if event.At.Before(weeklyCutoff) {
				continue
			}
			if event.ID != "" {
				if _, ok := seenMessages[event.ID]; ok {
					continue
				}
				seenMessages[event.ID] = struct{}{}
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
		return fmt.Errorf("stat transcript: %w", err)
	}
	state := p.files[path]
	if state == nil {
		state = &fileState{}
		p.files[path] = state
	}
	if info.Size() < state.offset {
		state.offset = 0
		state.events = nil
	}
	if info.Size() == state.offset {
		return nil
	}

	file, err := os.Open(path) //nolint:gosec // Path is discovered under the configured projects directory.
	if err != nil {
		return fmt.Errorf("open transcript: %w", err)
	}
	defer func() {
		_ = file.Close()
	}()
	if _, err := file.Seek(state.offset, io.SeekStart); err != nil {
		return fmt.Errorf("seek transcript: %w", err)
	}

	reader := bufio.NewReaderSize(file, 128*1024)
	consumed := state.offset
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			consumed += int64(len(line))
			p.parseLine(state, bytes.TrimSpace(line), info.ModTime())
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return fmt.Errorf("read transcript: %w", readErr)
		}
	}
	state.offset = consumed
	state.events = pruneEvents(state.events, cutoff)
	return nil
}

func (p *Provider) parseLine(state *fileState, line []byte, fallback time.Time) {
	if len(line) == 0 || line[0] != '{' {
		return
	}
	var event transcriptLine
	if err := json.Unmarshal(line, &event); err != nil {
		return
	}
	if event.Message.Usage == nil {
		return
	}
	at := parseTime(event.Timestamp)
	if at.IsZero() {
		at = fallback
	}
	model := event.Message.Model
	if model == "" {
		model = "unknown"
	}
	state.events = append(state.events, transcriptEvent{
		At:    at,
		ID:    event.Message.ID,
		Model: model,
		Tokens: usage.Tokens{
			Input:      event.Message.Usage.InputTokens,
			Output:     event.Message.Usage.OutputTokens,
			CacheRead:  event.Message.Usage.CacheReadInputTokens,
			CacheWrite: event.Message.Usage.CacheCreationTokens,
		},
	})
}

func pruneEvents(events []transcriptEvent, cutoff time.Time) []transcriptEvent {
	kept := events[:0]
	for _, event := range events {
		if !event.At.Before(cutoff) {
			kept = append(kept, event)
		}
	}
	return kept
}

func (s transcriptStats) models() []usage.ModelUsage {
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

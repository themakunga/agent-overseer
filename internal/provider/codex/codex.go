package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

const (
	defaultUsageURL = "https://chatgpt.com/backend-api/wham/usage"
	sessionWindow   = 5 * time.Hour
	weeklyWindow    = 7 * 24 * time.Hour
	rolloutHorizon  = weeklyWindow + time.Hour
)

var errNoSession = errors.New("no ChatGPT session; run codex login")

// Options configures the Codex provider.
type Options struct {
	Home     string
	UsageURL string
	Client   *http.Client
	Now      func() time.Time
}

// Provider reads Codex quota data from the ChatGPT backend and token totals
// from local rollout files.
type Provider struct {
	home     string
	usageURL string
	client   *http.Client
	now      func() time.Time

	mu    sync.Mutex
	files map[string]*fileState
}

// New returns a Codex provider.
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
	return &Provider{
		home:     opts.Home,
		usageURL: opts.UsageURL,
		client:   opts.Client,
		now:      opts.Now,
		files:    make(map[string]*fileState),
	}
}

// ID returns the stable provider identifier.
func (p *Provider) ID() string { return "codex" }

// Name returns the display name.
func (p *Provider) Name() string { return "Codex" }

// Fetch collects quota and token data.
func (p *Provider) Fetch(ctx context.Context) (usage.Report, error) {
	now := p.now()
	report := usage.Report{
		ID:        p.ID(),
		Name:      p.Name(),
		Vendor:    "OpenAI",
		UpdatedAt: now,
	}

	if p.home == "" {
		report.Status = usage.StatusError
		report.Error = "Codex home is not configured"
		return report, errors.New("codex home is not configured")
	}

	quota, quotaErr := p.fetchQuota(ctx, now)
	local, scanErr := p.scan(now)

	if quota == nil && local.latestQuota != nil {
		quota = local.latestQuota
		quota.Source = "rollout"
	}
	if quota != nil {
		report.Plan = quota.Plan
	}

	report.Windows = buildWindows(now, local, quota)
	report.SessionTokens = local.session
	report.WeeklyTokens = local.weekly
	report.SessionRequests = local.sessionRequests
	report.WeeklyRequests = local.weeklyRequests

	switch {
	case quota != nil && quota.Source == "api":
		report.Status = usage.StatusLive
		report.Source = "ChatGPT usage endpoint + local rollouts"
	case quota != nil:
		report.Status = usage.StatusPartial
		report.Source = "local rollout snapshot + local rollouts"
	case !local.session.Empty() || !local.weekly.Empty():
		report.Status = usage.StatusPartial
		report.Source = "local rollouts"
	case quotaErr != nil && !errors.Is(quotaErr, errNoSession):
		report.Status = usage.StatusError
	case scanErr != nil:
		report.Status = usage.StatusError
	default:
		report.Status = usage.StatusNoData
	}

	if quota != nil && quota.Stale {
		report.Stale = true
	}
	if quotaErr != nil && quota == nil {
		report.Error = fmt.Sprintf("live quota unavailable: %v", quotaErr)
	}
	if scanErr != nil {
		if report.Error != "" {
			report.Error += "; "
		}
		report.Error += "local rollouts: " + scanErr.Error()
	}

	report.Note = codexNote(now, quota, quotaErr, scanErr, local)
	return report, nil
}

func buildWindows(now time.Time, local rolloutStats, quota *quotaData) []usage.Window {
	session := usage.Window{
		ID:       "session",
		Label:    "5h",
		Name:     "Session",
		Unit:     "tokens",
		Used:     float64(local.session.Total()),
		Percent:  -1,
		Tokens:   local.session,
		Requests: local.sessionRequests,
		Source:   "local",
	}
	weekly := usage.Window{
		ID:       "weekly",
		Label:    "7d",
		Name:     "Weekly",
		Unit:     "tokens",
		Used:     float64(local.weekly.Total()),
		Percent:  -1,
		Tokens:   local.weekly,
		Requests: local.weeklyRequests,
		Source:   "local",
	}

	if quota != nil {
		applyQuota(&session, quota.Primary, now)
		applyQuota(&weekly, quota.Secondary, now)
	}
	windows := []usage.Window{session, weekly}
	if quota != nil {
		windows = append(windows, quota.Extra...)
	}
	return windows
}

func applyQuota(window *usage.Window, quota *quotaWindow, now time.Time) {
	if quota == nil {
		return
	}
	window.Unit = "percent"
	window.Source = "quota"
	window.Used = quota.UsedPercent
	window.Limit = 100
	window.Percent = quota.UsedPercent
	window.Stale = quota.Stale
	if !quota.ResetsAt.IsZero() {
		reset := quota.ResetsAt
		if !reset.After(now) {
			window.Percent = 0
			window.Used = 0
			window.Stale = true
		} else {
			window.ResetsAt = &reset
		}
	}
}

func codexNote(now time.Time, quota *quotaData, quotaErr, scanErr error, local rolloutStats) string {
	var notes []string
	switch {
	case quota != nil && quota.Source == "rollout":
		notes = append(notes, "Quota snapshot is from the latest local Codex rollout ("+ago(quota.At, now)+").")
	case quota == nil && quotaErr != nil:
		notes = append(notes, "Live quota unavailable ("+shortError(quotaErr)+"); showing local token accounting.")
	}
	if quota != nil && quota.Source == "api" && local.weekly.Empty() {
		notes = append(notes, "No local rollouts in the last 7 days.")
	}
	if scanErr != nil {
		notes = append(notes, "Local rollout scan failed: "+shortError(scanErr)+".")
	}
	if quota != nil && quota.Credits != "" {
		notes = append(notes, "Credits: "+quota.Credits+".")
	}
	return strings.Join(notes, " ")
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

type quotaData struct {
	At        time.Time
	Plan      string
	Primary   *quotaWindow
	Secondary *quotaWindow
	Extra     []usage.Window
	Credits   string
	Source    string
	Stale     bool
}

type quotaWindow struct {
	UsedPercent float64
	Window      time.Duration
	ResetsAt    time.Time
	Stale       bool
}

type usageResponse struct {
	PlanType  string `json:"plan_type"`
	RateLimit struct {
		Allowed         bool       `json:"allowed"`
		LimitReached    bool       `json:"limit_reached"`
		PrimaryWindow   *apiWindow `json:"primary_window"`
		SecondaryWindow *apiWindow `json:"secondary_window"`
	} `json:"rate_limit"`
	AdditionalRateLimits []struct {
		LimitName string `json:"limit_name"`
		RateLimit struct {
			PrimaryWindow   *apiWindow `json:"primary_window"`
			SecondaryWindow *apiWindow `json:"secondary_window"`
		} `json:"rate_limit"`
	} `json:"additional_rate_limits"`
	Credits struct {
		HasCredits bool   `json:"has_credits"`
		Balance    string `json:"balance"`
	} `json:"credits"`
}

type apiWindow struct {
	UsedPercent       float64 `json:"used_percent"`
	LimitWindowSecond int64   `json:"limit_window_seconds"`
	ResetAfterSeconds int64   `json:"reset_after_seconds"`
	ResetAt           int64   `json:"reset_at"`
}

func (p *Provider) fetchQuota(ctx context.Context, now time.Time) (*quotaData, error) {
	auth, err := readAuth(filepath.Join(p.home, "auth.json"))
	if err != nil {
		return nil, err
	}
	if auth.Tokens.AccessToken == "" {
		return nil, errNoSession
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, p.usageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build usage request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+auth.Tokens.AccessToken)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "agent-overseer")
	if auth.Tokens.AccountID != "" {
		request.Header.Set("ChatGPT-Account-Id", auth.Tokens.AccountID)
	}

	response, err := p.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request usage: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized {
			return nil, errNoSession
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 256))
		return nil, fmt.Errorf("usage endpoint returned HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload usageResponse
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode usage response: %w", err)
	}

	quota := &quotaData{
		At:     now,
		Plan:   payload.PlanType,
		Source: "api",
	}
	quota.Primary = apiToWindow(payload.RateLimit.PrimaryWindow, now)
	quota.Secondary = apiToWindow(payload.RateLimit.SecondaryWindow, now)
	if payload.Credits.HasCredits && payload.Credits.Balance != "" {
		quota.Credits = payload.Credits.Balance
	}
	for _, extra := range payload.AdditionalRateLimits {
		name := extra.LimitName
		if name == "" {
			name = "extra"
		}
		if window := apiToWindow(extra.RateLimit.PrimaryWindow, now); window != nil {
			quota.Extra = append(quota.Extra, extraWindow(name, "5h", window, now))
		}
		if window := apiToWindow(extra.RateLimit.SecondaryWindow, now); window != nil {
			quota.Extra = append(quota.Extra, extraWindow(name, "7d", window, now))
		}
	}
	return quota, nil
}

func apiToWindow(window *apiWindow, now time.Time) *quotaWindow {
	if window == nil {
		return nil
	}
	result := &quotaWindow{
		UsedPercent: window.UsedPercent,
		Window:      time.Duration(window.LimitWindowSecond) * time.Second,
	}
	if window.ResetAt > 0 {
		result.ResetsAt = time.Unix(window.ResetAt, 0)
	} else if window.ResetAfterSeconds > 0 {
		result.ResetsAt = now.Add(time.Duration(window.ResetAfterSeconds) * time.Second)
	}
	return result
}

func extraWindow(name, label string, window *quotaWindow, now time.Time) usage.Window {
	result := usage.Window{
		ID:      "extra-" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-" + label,
		Label:   label,
		Name:    name,
		Unit:    "percent",
		Used:    window.UsedPercent,
		Limit:   100,
		Percent: window.UsedPercent,
		Source:  "quota",
	}
	if !window.ResetsAt.IsZero() && window.ResetsAt.After(now) {
		reset := window.ResetsAt
		result.ResetsAt = &reset
	}
	return result
}

type authFile struct {
	Tokens struct {
		AccessToken string `json:"access_token"`
		AccountID   string `json:"account_id"`
	} `json:"tokens"`
	AuthMode string `json:"auth_mode"`
}

func readAuth(path string) (authFile, error) {
	var auth authFile
	data, err := os.ReadFile(path) //nolint:gosec // Path is derived from the configured Codex home.
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return auth, errNoSession
		}
		return auth, fmt.Errorf("read Codex auth.json: %w", err)
	}
	if err := json.Unmarshal(data, &auth); err != nil {
		return auth, fmt.Errorf("decode Codex auth.json: %w", err)
	}
	if auth.AuthMode != "" && auth.AuthMode != "chatgpt" && auth.AuthMode != "oauth" {
		return auth, fmt.Errorf("codex auth mode %q does not expose plan quotas", auth.AuthMode)
	}
	return auth, nil
}

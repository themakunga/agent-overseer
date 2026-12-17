// Package usage defines the provider-independent usage model rendered by the
// dashboard.
package usage

import "time"

// Status describes how complete a provider report is.
type Status string

const (
	// StatusLive means the report contains fresh quota data.
	StatusLive Status = "live"
	// StatusPartial means the report contains local accounting but no fresh quota.
	StatusPartial Status = "partial"
	// StatusNoData means the provider is installed but no usage was found.
	StatusNoData Status = "no_data"
	// StatusError means the provider could not be read.
	StatusError Status = "error"
)

// Tokens is the token accounting for one or more requests.
type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning,omitempty"`
	CacheRead  int64 `json:"cache_read,omitempty"`
	CacheWrite int64 `json:"cache_write,omitempty"`
}

// Add accumulates other into t.
func (t *Tokens) Add(other Tokens) {
	t.Input += other.Input
	t.Output += other.Output
	t.Reasoning += other.Reasoning
	t.CacheRead += other.CacheRead
	t.CacheWrite += other.CacheWrite
}

// Total returns the sum of input, output, reasoning and cache tokens. Cached
// tokens are processed context and count toward local usage budgets even when
// a provider reports them separately.
func (t Tokens) Total() int64 {
	return t.Read() + t.Written()
}

// Read counts input and cached input tokens.
func (t Tokens) Read() int64 { return t.Input + t.CacheRead }

// Written counts generated tokens and cache writes.
func (t Tokens) Written() int64 { return t.Output + t.Reasoning + t.CacheWrite }

// Empty reports whether no token counters were recorded.
func (t Tokens) Empty() bool {
	return t == Tokens{}
}

// Window is a single limit or accounting window.
type Window struct {
	ID       string     `json:"id"`
	Label    string     `json:"label"`
	Name     string     `json:"name"`
	Unit     string     `json:"unit"`
	Used     float64    `json:"used"`
	Limit    float64    `json:"limit,omitempty"`
	Percent  float64    `json:"percent"`
	ResetsAt *time.Time `json:"resets_at,omitempty"`
	Stale    bool       `json:"stale,omitempty"`
	Tokens   Tokens     `json:"tokens,omitempty"`
	Requests int        `json:"requests,omitempty"`
	Source   string     `json:"source,omitempty"`
}

// HasPercent reports whether the window has a usable percentage.
func (w Window) HasPercent() bool {
	return w.Percent >= 0
}

// IsPercent reports whether the window is expressed as a percentage of a
// provider quota.
func (w Window) IsPercent() bool {
	return w.Unit == "percent"
}

// ModelUsage is the usage attributed to one model.
type ModelUsage struct {
	Provider        string    `json:"provider,omitempty"`
	Model           string    `json:"model"`
	Requests        int       `json:"requests"`
	Tokens          Tokens    `json:"tokens"`
	TokensPerSecond float64   `json:"tokens_per_second,omitempty"`
	Cost            float64   `json:"cost,omitempty"`
	LastUsed        time.Time `json:"last_used"`
}

// Report is the dashboard representation of one provider.
type Report struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Vendor  string       `json:"vendor"`
	Plan    string       `json:"plan,omitempty"`
	Status  Status       `json:"status"`
	Windows []Window     `json:"windows"`
	Models  []ModelUsage `json:"models,omitempty"`
	// SessionTokens and WeeklyTokens are local token totals independent of the
	// quota windows. They keep 5h/7d accounting visible when a provider exposes
	// a different quota shape (for example Gemini's daily per-model quotas).
	SessionTokens   Tokens    `json:"session_tokens,omitempty"`
	WeeklyTokens    Tokens    `json:"weekly_tokens,omitempty"`
	SessionRequests int       `json:"session_requests,omitempty"`
	WeeklyRequests  int       `json:"weekly_requests,omitempty"`
	Note            string    `json:"note,omitempty"`
	Error           string    `json:"error,omitempty"`
	Source          string    `json:"source,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
	Stale           bool      `json:"stale,omitempty"`
}

// Window returns the window with the given ID.
func (r Report) Window(id string) (Window, bool) {
	for _, w := range r.Windows {
		if w.ID == id {
			return w, true
		}
	}
	return Window{}, false
}

// HasUsage reports whether the report carries any quota or token data.
func (r Report) HasUsage() bool {
	for _, w := range r.Windows {
		if w.HasPercent() || w.Used > 0 || !w.Tokens.Empty() {
			return true
		}
	}
	return false
}

// TotalFor sums token accounting for all windows whose ID matches the
// predicate. It is used by the text output.
func (r Report) TotalFor(match func(Window) bool) Tokens {
	var total Tokens
	for _, w := range r.Windows {
		if match(w) {
			total.Add(w.Tokens)
		}
	}
	return total
}

package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/themakunga/agent-overseer/internal/usage"
)

type rolloutStats struct {
	session         usage.Tokens
	weekly          usage.Tokens
	sessionRequests int
	weeklyRequests  int
	latestQuota     *quotaData
}

type turn struct {
	At     time.Time
	Tokens usage.Tokens
}

type fileState struct {
	offset int64
	turns  []turn
	quotas []quotaData
}

type rolloutLine struct {
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"`
	Payload   struct {
		Type string `json:"type"`
		Info *struct {
			LastTokenUsage *tokenUsage `json:"last_token_usage"`
		} `json:"info"`
		RateLimits *rolloutRateLimits `json:"rate_limits"`
	} `json:"payload"`
}

type tokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

type rolloutRateLimits struct {
	LimitID   string `json:"limit_id"`
	LimitName string `json:"limit_name"`
	Primary   *struct {
		UsedPercent   float64 `json:"used_percent"`
		WindowMinutes int64   `json:"window_minutes"`
		ResetsAt      int64   `json:"resets_at"`
	} `json:"primary"`
	Secondary *struct {
		UsedPercent   float64 `json:"used_percent"`
		WindowMinutes int64   `json:"window_minutes"`
		ResetsAt      int64   `json:"resets_at"`
	} `json:"secondary"`
	Credits struct {
		HasCredits bool   `json:"has_credits"`
		Balance    string `json:"balance"`
	} `json:"credits"`
	PlanType string `json:"plan_type"`
}

func (p *Provider) scan(now time.Time) (rolloutStats, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	var empty rolloutStats
	sessionsDir := filepath.Join(p.home, "sessions")
	cutoff := now.Add(-rolloutHorizon)

	files := make([]string, 0, len(p.files))
	walkErr := filepath.WalkDir(sessionsDir, func(path string, entry fs.DirEntry, err error) error {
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
		return empty, walkErr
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

	stats := empty
	sessionCutoff := now.Add(-sessionWindow)
	weeklyCutoff := now.Add(-weeklyWindow)
	var latest time.Time
	var latestQuota *quotaData

	for _, state := range p.files {
		for _, event := range state.turns {
			if event.At.Before(weeklyCutoff) {
				continue
			}
			stats.weekly.Add(event.Tokens)
			stats.weeklyRequests++
			if !event.At.Before(sessionCutoff) {
				stats.session.Add(event.Tokens)
				stats.sessionRequests++
			}
		}
		for index := range state.quotas {
			sample := state.quotas[index]
			if latestQuota == nil || sample.At.After(latest) {
				copy := sample
				latestQuota = &copy
				latest = sample.At
			}
		}
	}

	if latestQuota != nil {
		latestQuota.Stale = now.Sub(latestQuota.At) > 10*time.Minute
	}
	stats.latestQuota = latestQuota
	return stats, nil
}

func (p *Provider) readFile(path string, cutoff time.Time) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat rollout: %w", err)
	}
	state := p.files[path]
	if state == nil {
		state = &fileState{}
		p.files[path] = state
	}
	if info.Size() < state.offset {
		state.offset = 0
		state.turns = nil
		state.quotas = nil
	}
	if info.Size() == state.offset {
		return nil
	}

	file, err := os.Open(path) //nolint:gosec // Path is discovered under the configured sessions directory.
	if err != nil {
		return fmt.Errorf("open rollout: %w", err)
	}
	defer func() {
		_ = file.Close()
	}()

	if _, err := file.Seek(state.offset, io.SeekStart); err != nil {
		state.offset = 0
		state.turns = nil
		state.quotas = nil
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("seek rollout: %w", err)
		}
	}

	reader := bufio.NewReaderSize(file, 128*1024)
	consumed := state.offset
	modTime := info.ModTime()
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			consumed += int64(len(line))
			p.parseLine(state, bytes.TrimSpace(line), modTime)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return fmt.Errorf("read rollout: %w", readErr)
		}
	}
	state.offset = consumed

	state.turns = pruneTurns(state.turns, cutoff)
	quotaCutoff := cutoff.Add(-23 * 24 * time.Hour)
	state.quotas = pruneQuotas(state.quotas, quotaCutoff)
	return nil
}

func (p *Provider) parseLine(state *fileState, line []byte, modTime time.Time) {
	if len(line) == 0 || line[0] != '{' {
		return
	}
	var event rolloutLine
	if err := json.Unmarshal(line, &event); err != nil {
		return
	}
	at := event.Timestamp
	if at.IsZero() {
		at = modTime
	}

	if event.Payload.Type == "token_count" {
		if event.Payload.Info != nil && event.Payload.Info.LastTokenUsage != nil {
			raw := event.Payload.Info.LastTokenUsage
			if raw.TotalTokens > 0 || raw.InputTokens > 0 || raw.OutputTokens > 0 {
				state.turns = append(state.turns, turn{
					At: at,
					Tokens: usage.Tokens{
						Input:      max(0, raw.InputTokens-raw.CachedInputTokens),
						Output:     raw.OutputTokens,
						CacheRead:  raw.CachedInputTokens,
						CacheWrite: raw.CacheWriteInputTokens,
					},
				})
			}
		}
		if quota := event.Payload.RateLimits.toQuota(at); quota != nil {
			state.quotas = append(state.quotas, *quota)
		}
	}
}

func (r *rolloutRateLimits) toQuota(at time.Time) *quotaData {
	if r == nil || (r.Primary == nil && r.Secondary == nil) {
		return nil
	}
	quota := &quotaData{
		At:     at,
		Plan:   r.PlanType,
		Source: "rollout",
	}
	if r.Primary != nil {
		quota.Primary = &quotaWindow{
			UsedPercent: r.Primary.UsedPercent,
			Window:      time.Duration(r.Primary.WindowMinutes) * time.Minute,
			ResetsAt:    unixOrZero(r.Primary.ResetsAt),
		}
	}
	if r.Secondary != nil {
		quota.Secondary = &quotaWindow{
			UsedPercent: r.Secondary.UsedPercent,
			Window:      time.Duration(r.Secondary.WindowMinutes) * time.Minute,
			ResetsAt:    unixOrZero(r.Secondary.ResetsAt),
		}
	}
	// Some Codex builds report the 7-day window first. Preserve the semantic
	// labels by ordering on the advertised window length.
	if quota.Primary != nil && quota.Secondary != nil &&
		quota.Primary.Window > 24*time.Hour && quota.Secondary.Window <= 24*time.Hour {
		quota.Primary, quota.Secondary = quota.Secondary, quota.Primary
	}
	if r.Credits.HasCredits && r.Credits.Balance != "" {
		quota.Credits = r.Credits.Balance
	}
	return quota
}

func unixOrZero(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.Unix(value, 0)
}

func pruneTurns(events []turn, cutoff time.Time) []turn {
	kept := events[:0]
	for _, event := range events {
		if !event.At.Before(cutoff) {
			kept = append(kept, event)
		}
	}
	return kept
}

func pruneQuotas(quotas []quotaData, cutoff time.Time) []quotaData {
	kept := quotas[:0]
	for _, quota := range quotas {
		if !quota.At.Before(cutoff) {
			kept = append(kept, quota)
		}
	}
	return kept
}

# Agent Overseer

A terminal dashboard for the usage limits and token consumption of the AI coding
agents installed on your machine. It watches Codex, Claude Code, Gemini CLI,
OpenCode, and DeepSeek Harness, refreshes in the background, and displays each
provider in a compact card in the Tokyo Night Storm palette.

```
╭─ CODEX · OpenAI · plus ───────────────────────── LIVE ─╮
│ 5h Session   ███████████▌░░░░░░░      61% 3h 00m       │
│ 7d Weekly    ██████████████▎░░░░      75% 4d 00h       │
│ 5h in 1m · out 200k                           just now │
│                                                        │
╰────────────────────────────────────────────────────────╯

╭─ OPENCODE · local models ────────────────────── LOCAL ─╮
│ All time           1.3m tokens  Read 1.2m · Write 100k │
│ 7d                  860k tokens  Read 790k · Write 70k │
│ 5h                  220k tokens  Read 200k · Write 20k │
│ Enter for model speeds                                 │
╰────────────────────────────────────────────────────────╯
```

## What it shows

Provider cards appear in a vertical list. The dashboard, `--once`, and `--json`
omit agents without session or quota data. Collection errors remain visible.
Quota cards show their first two available windows:

- **5h / session window** — the rolling five-hour quota, or local token accounting
  when the vendor publishes no quota.
- **7d / weekly window** — the rolling weekly quota or local token total.
- **Additional windows** — Gemini quota tiers and Codex extra rate limits are
  available in the provider detail view.
- **Per-model detail** — press `enter` to see requests, input, output and cache
  tokens for locally recorded models. The view is limited by terminal height.

When a provider exposes a quota, the bar and percentage use the vendor's data.
The card shows local token totals when quota data is unavailable.

### OpenCode

OpenCode tracks models recorded under the `local` provider. Its card shows
token counts for all recorded history, the last seven days, and the last five
hours. **Read** includes input and cache reads. **Write** includes output,
reasoning, and cache writes. Narrow terminals use **R** and **W** for these
labels.

The dashboard and plain-text report use compact counts such as `1k` for 1,000,
`1.3k` for 1,300, and `1m` for 1,000,000. Use `--json` for exact counts.

Select OpenCode and press `enter` for the historical read and write totals,
request counts, and average generation speed for each local model. The rate
divides output and reasoning tokens by the total time from first token to
stream end across turns with valid timings. Models without timing data show
`— tok/s`. The detail also lists configured local models with no recorded usage.

Example model line from `agent-overseer --once`:

```text
local/flash  Read 1.2m · Write 100k  ·  42.5 tok/s  ·  120 req
```

## Providers and data sources

| Provider | Quota source | Local token source | Notes |
| --- | --- | --- | --- |
| Codex | `chatgpt.com/backend-api/wham/usage` with the OAuth token from `~/.codex/auth.json` | `~/.codex/sessions/**/*.jsonl` (`token_count` events) | Falls back to the newest `rate_limits` snapshot in the rollout files. |
| Claude Code | `api.anthropic.com/api/oauth/usage` (`anthropic-beta: oauth-2025-04-20`) | `~/.claude/projects/**/*.jsonl`, deduplicated by message ID | Token from `CLAUDE_CODE_OAUTH_TOKEN`, `.credentials.json`, or the macOS Keychain. Responses are cached to avoid rate limits. |
| Gemini CLI | `cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota` when `~/.gemini/oauth_creds.json` exists | `~/.gemini/tmp` and `~/.gemini/history` | Consumer OAuth quotas were retired in 2026; the endpoint mainly serves Workspace and enterprise accounts. Gemini reports daily per-model buckets, not 5h/7d quotas. |
| OpenCode | None | `~/.local/share/opencode/opencode.db` (`session_message` assistant rows) | Tracks tokens and requests for models recorded under the `local` provider ID, including aliases such as `local/flash` and `local/reasoning`. |
| DeepSeek Harness | None | `~/.dsh/storages/session_projcache/sessions/*.json` or the corresponding directory under `DSH_HOME` | Shows all-time read and write totals from cached `dsh` sessions. Session caches can lag behind the live session log. |

These quota endpoints are undocumented and can change or rate-limit at any time.
Available local accounting and fallback snapshots are shown when live quota data
cannot be retrieved.

## Install

Download the archive for your operating system and architecture from
[GitHub Releases](https://github.com/themakunga/agent-overseer/releases). Each
release includes Linux, macOS, and Windows builds for x86-64 and ARM64, plus
`SHA256SUMS` to verify the archives.

### Nix

With flakes enabled, run Agent Overseer on x86-64 or ARM64 Linux, or on
Apple Silicon macOS:

```sh
nix run github:themakunga/agent-overseer
```

To install it in your Nix profile:

```sh
nix profile install github:themakunga/agent-overseer
```

Append a release tag to the flake URL, such as `github:themakunga/agent-overseer/v0.0.1`,
to install a specific version. From a checkout, use `nix run .` or `nix build .`.

### Build from source

Building from source requires Go 1.26.12 or newer.

```sh
go install github.com/themakunga/agent-overseer/cmd/agent-overseer@latest
```

Or build from a checkout:

```sh
git clone https://github.com/themakunga/agent-overseer.git
cd agent-overseer
make build
./agent-overseer
```

Run `make` to list available targets. `make install` installs the binary to
`~/.local/bin` by default; ensure that directory is on your `PATH`.

## Usage

```sh
agent-overseer            # interactive dashboard
agent-overseer --once     # plain-text report
agent-overseer --json     # machine-readable report
agent-overseer --version
agent-overseer --config ~/.config/agent-overseer/config.toml
```

### Keys

| Key | Action |
| --- | --- |
| `↑` / `k`, `↓` / `j` | Move selection |
| `tab`, `shift+tab` | Next or previous provider |
| `1`–`5` | Jump to a visible provider by position |
| `enter` | Open provider detail |
| `esc` | Close detail or help |
| `r` | Refresh now |
| `?` | Help |
| `q`, `ctrl+c` | Quit |

The dashboard refreshes every 30 seconds by default and keeps the previous values
on screen when a refresh fails.

## Configuration

Configuration is optional. Without a file, all providers are enabled with paths
resolved from the current user. The default location is
`~/.config/agent-overseer/config.toml` (or `$XDG_CONFIG_HOME`). Pass `--config`
to use another file; an explicitly requested file must exist.

```toml
refresh_interval = "30s"

[providers.codex]
enabled = true
home = "~/.codex"

[providers.claude]
enabled = true
dir = "~/.claude"
use_keychain = true
# Optional budgets turn local token counts into a percentage bar.
session_token_budget = 0
weekly_token_budget = 0

[providers.gemini]
enabled = true
home = "~/.gemini"
session_token_budget = 0
weekly_token_budget = 0

[providers.opencode]
enabled = true
database = "~/.local/share/opencode/opencode.db"

[providers.deepseek]
enabled = true
# Defaults to DSH_HOME or ~/.dsh when omitted.
# home = "~/.dsh"
```

Relative paths resolve against the configuration file's directory. Durations are
clamped between 5 seconds and 1 hour.
Older OpenCode configurations can still contain `free_only` and budget
settings. The monitor ignores these keys for OpenCode.
The proposed `~/.agent-overseer.yaml` configuration is not implemented yet.

## Development

```sh
make            # show available targets
make fmt        # gofmt
make test       # unit tests
make race       # tests with the race detector
make lint       # golangci-lint
make build      # build ./agent-overseer
make install    # install to ~/.local/bin (override PREFIX or BINDIR)
make uninstall  # remove the installed binary
make vet        # go vet
make clean      # remove the local binary
```

GitHub Actions runs tests with the race detector, `go vet`, golangci-lint
(including gosec), module checksum verification, and govulncheck on pushes
to `main` and pull requests targeting it.

See [CONTRIBUTING.md](CONTRIBUTING.md) for the pull request and review process.

## Releases

In GitHub Actions, open **Release**, select **Run workflow** on `main`, and
choose `patch`, `minor`, or `major`. The workflow bumps the highest stable
`vMAJOR.MINOR.PATCH` tag, starting from `v0.0.0` when no stable tag exists.
After the CI jobs pass, it builds all six archives and publishes them with
SHA-256 checksums, generated release notes, and GitHub's source archives for
the tagged commit.

## Design notes

```mermaid
flowchart TD
    Config["Defaults and optional TOML config"] --> App["Agent Overseer"]
    App --> Collector["Concurrent collector"]
    Collector --> Codex["Codex provider"]
    Collector --> Claude["Claude provider"]
    Collector --> Gemini["Gemini provider"]
    Collector --> OpenCode["OpenCode provider"]
    Collector --> DeepSeek["DeepSeek provider"]

    Codex --> CodexAPI["ChatGPT quota API"]
    Codex --> CodexLogs["Local Codex rollouts"]
    Claude --> ClaudeAPI["Anthropic quota API"]
    Claude --> ClaudeLogs["Local Claude transcripts"]
    Gemini --> GeminiAPI["Cloud Code quota API"]
    Gemini --> GeminiLogs["Local Gemini sessions"]
    OpenCode --> OpenCodeDB["Local OpenCode SQLite database"]
    DeepSeek --> DeepSeekCache["DeepSeek Harness session cache"]

    Codex --> Reports["Reports with data or errors"]
    Claude --> Reports
    Gemini --> Reports
    OpenCode --> Reports
    DeepSeek --> Reports
    Reports --> TUI["Interactive dashboard"]
    Reports --> Text["One-shot text or JSON"]
    TUI -->|"Periodic or manual refresh"| Collector
```

- A provider implementation lives in `internal/provider/<name>` and returns a
  `usage.Report`. The collector runs providers concurrently and never lets one
  failure blank the dashboard.
- Rollout and transcript files are read incrementally: each file keeps a byte
  offset and is truncated from the in-memory window as events age out. A 100 MB
  session log is not re-read on every refresh.
- OpenCode is opened read-only through `modernc.org/sqlite`, a pure Go driver, so
  no C toolchain is required.
- Everything is derived from local files and first-party endpoints. No telemetry,
  no proxy, no credentials leave the machine except to the vendor that issued
  them.

## License

MIT. See [LICENSE](LICENSE).

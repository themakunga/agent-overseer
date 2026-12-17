package tui

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/themakunga/agent-overseer/internal/collector"
	"github.com/themakunga/agent-overseer/internal/config"
	"github.com/themakunga/agent-overseer/internal/theme"
	"github.com/themakunga/agent-overseer/internal/usage"
)

type reportsMsg struct {
	reports []usage.Report
}

type tickMsg time.Time

// Model is the Bubble Tea program state.
type Model struct {
	cfg       config.Config
	collector *collector.Collector
	version   string
	now       func() time.Time

	reports   []usage.Report
	selected  int
	detail    bool
	help      bool
	loading   bool
	width     int
	height    int
	lastFetch time.Time
	nextFetch time.Time
	spinner   spinner.Model
}

// New returns a dashboard model.
func New(cfg config.Config, source *collector.Collector, version string) Model {
	style := lipgloss.NewStyle().Foreground(theme.Cyan)
	return Model{
		cfg:       cfg,
		collector: source,
		version:   version,
		now:       time.Now,
		loading:   true,
		width:     110,
		height:    34,
		nextFetch: time.Now().Add(time.Duration(cfg.RefreshInterval)),
		spinner:   spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(style)),
	}
}

// Init starts the first refresh, the spinner and the one-second clock.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, tickCmd(), m.fetchCmd())
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case reportsMsg:
		selected := m.current()
		m.reports = mergeReports(m.reports, msg.reports)
		m.loading = false
		m.lastFetch = m.now()
		m.nextFetch = m.lastFetch.Add(time.Duration(m.cfg.RefreshInterval))
		if m.selected >= len(m.reports) {
			m.selected = max(0, len(m.reports)-1)
		}
		if selected != nil {
			for index, report := range m.reports {
				if report.ID == selected.ID {
					m.selected = index
					return m, nil
				}
			}
			m.detail = false
		}
		return m, nil
	case tickMsg:
		commands := []tea.Cmd{tickCmd()}
		if !m.loading && !m.now().Before(m.nextFetch) {
			m.loading = true
			commands = append(commands, m.fetchCmd())
		}
		return m, tea.Batch(commands...)
	case spinner.TickMsg:
		var command tea.Cmd
		m.spinner, command = m.spinner.Update(msg)
		return m, command
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	default:
		return m, nil
	}
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	if m.help {
		if key == "q" {
			return m, tea.Quit
		}
		m.help = false
		return m, nil
	}
	if m.detail {
		switch key {
		case "q":
			return m, tea.Quit
		case "esc", "enter", "left", "h", "backspace":
			m.detail = false
			return m, nil
		case "r":
			return m.refresh()
		}
		return m, nil
	}

	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.help = true
	case "enter":
		if len(m.reports) > 0 {
			m.detail = true
		}
	case "up", "k":
		if m.selected > 0 {
			m.selected--
		}
	case "down", "j":
		if m.selected < len(m.reports)-1 {
			m.selected++
		}
	case "home", "g":
		m.selected = 0
	case "end", "G":
		m.selected = max(0, len(m.reports)-1)
	case "tab":
		if len(m.reports) > 0 {
			m.selected = (m.selected + 1) % len(m.reports)
		}
	case "shift+tab":
		if len(m.reports) > 0 {
			m.selected = (m.selected - 1 + len(m.reports)) % len(m.reports)
		}
	case "r":
		return m.refresh()
	case "1", "2", "3", "4", "5":
		index := int(key[0] - '1')
		if index < len(m.reports) {
			m.selected = index
		}
	}
	return m, nil
}

func (m Model) refresh() (tea.Model, tea.Cmd) {
	if m.loading {
		return m, nil
	}
	m.loading = true
	m.nextFetch = m.now().Add(time.Duration(m.cfg.RefreshInterval))
	return m, m.fetchCmd()
}

func (m Model) fetchCmd() tea.Cmd {
	source := m.collector
	return func() tea.Msg {
		if source == nil {
			return reportsMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		return reportsMsg{reports: source.Collect(ctx)}
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(at time.Time) tea.Msg {
		return tickMsg(at)
	})
}

func mergeReports(previous, incoming []usage.Report) []usage.Report {
	old := make(map[string]usage.Report, len(previous))
	for _, report := range previous {
		old[report.ID] = report
	}
	merged := make([]usage.Report, len(incoming))
	for index, report := range incoming {
		prior, ok := old[report.ID]
		if !ok || !prior.HasUsage() {
			merged[index] = report
			continue
		}
		if report.Error == "" && report.HasUsage() {
			merged[index] = report
			continue
		}
		if report.Error == "" {
			merged[index] = report
			continue
		}
		prior.Error = report.Error
		prior.Note = joinNotes(prior.Note, report.Note)
		prior.Stale = true
		if prior.Status == usage.StatusLive {
			prior.Status = usage.StatusPartial
		}
		merged[index] = prior
	}
	return merged
}

func joinNotes(first, second string) string {
	switch {
	case first == "":
		return second
	case second == "":
		return first
	case strings.Contains(first, second):
		return first
	default:
		return first + " " + second
	}
}

func (m Model) current() *usage.Report {
	if m.selected < 0 || m.selected >= len(m.reports) {
		return nil
	}
	return &m.reports[m.selected]
}

package tui

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/themakunga/agent-overseer/internal/format"
	"github.com/themakunga/agent-overseer/internal/theme"
	"github.com/themakunga/agent-overseer/internal/usage"
)

const (
	cardHeight  = 6
	cardGap     = 1
	headerLines = 3
	footerLines = 1
)

var (
	titleStyle = lipgloss.NewStyle().
			Foreground(theme.Purple).
			Bold(true)
	clockStyle = lipgloss.NewStyle().
			Foreground(theme.FgDim)
	subtitleStyle = lipgloss.NewStyle().
			Foreground(theme.Comment)
	separatorStyle = lipgloss.NewStyle().
			Foreground(theme.Border)
	selectedBorderStyle = lipgloss.NewStyle().
				Foreground(theme.Purple)
	cardBorderStyle = lipgloss.NewStyle().
			Foreground(theme.Border)
	cardTitleStyle = lipgloss.NewStyle().
			Foreground(theme.Fg).
			Bold(true)
	keyStyle = lipgloss.NewStyle().
			Foreground(theme.Cyan)
	helpStyle = lipgloss.NewStyle().
			Foreground(theme.Comment)
	errorStyle = lipgloss.NewStyle().
			Foreground(theme.Red)
)

// View implements tea.Model.
func (m Model) View() tea.View {
	content := m.render()
	view := tea.NewView(content)
	view.AltScreen = true
	return view
}

func (m Model) render() string {
	width := m.width
	if width <= 0 {
		width = 110
	}
	height := m.height
	if height <= 0 {
		height = 34
	}
	contentWidth := min(max(24, width-2), 140)
	bodyHeight := max(1, height-headerLines-footerLines)

	var body string
	switch {
	case m.help:
		body = m.helpView(contentWidth, bodyHeight)
	case m.detail:
		body = m.detailView(contentWidth, bodyHeight)
	default:
		body = m.dashboardView(contentWidth, bodyHeight)
	}

	view := strings.Join([]string{
		m.headerView(contentWidth),
		fitHeight(body, bodyHeight),
		m.footerView(contentWidth),
	}, "\n")
	return fitHeight(view, height)
}

func (m Model) headerView(width int) string {
	now := m.now()
	left := titleStyle.Render("AGENT OVERSEER")
	right := clockStyle.Render(now.Format("Mon 02 Jan · 15:04:05"))
	lineOne := format.JoinBetween(left, right, width)

	subtitle := subtitleStyle.Render("usage and limits")
	status := m.headerStatus(now)
	lineTwo := format.JoinBetween(subtitle, status, width)

	return lineOne + "\n" + lineTwo + "\n" + separatorStyle.Render(strings.Repeat("─", width))
}

func (m Model) headerStatus(now time.Time) string {
	if m.loading {
		return m.spinner.View() + subtitleStyle.Render(" refreshing")
	}
	color := theme.Green
	label := "live"
	for _, report := range m.reports {
		if report.Error != "" && !report.HasUsage() {
			color = theme.Red
			label = "attention"
			break
		}
		if report.Stale || report.Status == usage.StatusPartial || report.Status == usage.StatusNoData {
			color = theme.Yellow
			label = "partial"
		}
	}
	if len(m.reports) == 0 {
		return subtitleStyle.Render("waiting for data")
	}
	dot := lipgloss.NewStyle().Foreground(color).Render("●")
	remaining := m.nextFetch.Sub(now)
	if remaining < 0 {
		remaining = 0
	}
	return dot + " " + subtitleStyle.Render(label+" · next in "+format.Duration(remaining))
}

func (m Model) footerView(width int) string {
	keys := keyStyle.Render("↑↓") + helpStyle.Render(" select  ") +
		keyStyle.Render("enter") + helpStyle.Render(" detail  ") +
		keyStyle.Render("tab") + helpStyle.Render(" next  ") +
		keyStyle.Render("r") + helpStyle.Render(" refresh  ") +
		keyStyle.Render("?") + helpStyle.Render(" help  ") +
		keyStyle.Render("q") + helpStyle.Render(" quit")
	right := helpStyle.Render("v" + m.version + " · updated " + format.Ago(m.lastFetch, m.now()))
	return format.JoinBetween(keys, right, width)
}

func (m Model) dashboardView(width, height int) string {
	if len(m.reports) == 0 {
		return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center,
			helpStyle.Render("No agent sessions or quota data available."))
	}

	cardWidth := max(32, width)
	perPage := max(1, (height+cardGap)/(cardHeight+cardGap))
	offset := max(0, m.selected-perPage+1)
	if offset > max(0, len(m.reports)-perPage) {
		offset = max(0, len(m.reports)-perPage)
	}

	var rows []string
	for index := offset; index < len(m.reports) && index < offset+perPage; index++ {
		rows = append(rows, m.renderCard(m.reports[index], cardWidth, index == m.selected))
	}
	body := strings.Join(rows, strings.Repeat("\n", cardGap+1))
	return lipgloss.Place(width, height, lipgloss.Left, lipgloss.Top, body)
}

func (m Model) renderCard(report usage.Report, width int, selected bool) string {
	inner := width - 4
	borderStyle := cardBorderStyle
	if selected {
		borderStyle = selectedBorderStyle
	}

	title := strings.ToUpper(report.Name)
	if report.Vendor != "" && !strings.EqualFold(report.Vendor, report.Name) {
		title += " · " + report.Vendor
	}
	if report.Plan != "" {
		title += " · " + report.Plan
	}
	status := reportStatus(report)
	statusStyle := lipgloss.NewStyle().Foreground(reportStatusColor(report)).Bold(true)
	maxTitle := width - 10 - lipgloss.Width(status)
	if maxTitle < 8 {
		maxTitle = 8
	}
	title = format.Truncate(title, maxTitle)
	fill := width - 8 - lipgloss.Width(title) - lipgloss.Width(status)
	if fill < 2 {
		fill = 2
	}

	var lines []string
	lines = append(lines, borderStyle.Render("╭─ ")+
		cardTitleStyle.Render(title)+
		borderStyle.Render(" "+strings.Repeat("─", fill)+" ")+
		statusStyle.Render(status)+
		borderStyle.Render(" ─╮"))

	now := m.now()
	if _, hasTotal := report.Window("all_time"); hasTotal || report.ID == "opencode" {
		for _, window := range report.Windows {
			lines = append(lines, cardRow(tokenWindowRow(window, inner), inner, borderStyle))
		}
		for len(lines) < cardHeight-2 {
			lines = append(lines, cardRow("", inner, borderStyle))
		}
	} else {
		if len(report.Windows) > 0 {
			lines = append(lines, cardRow(windowRow(report.Windows[0], inner, now), inner, borderStyle))
		} else {
			lines = append(lines, cardRow(helpStyle.Render("No limit windows reported."), inner, borderStyle))
		}
		switch {
		case len(report.Windows) > 1:
			lines = append(lines, cardRow(windowRow(report.Windows[1], inner, now), inner, borderStyle))
		case !report.WeeklyTokens.Empty():
			lines = append(lines, cardRow(helpStyle.Render("Local 7d: "+tokenLine(report.WeeklyTokens)), inner, borderStyle))
		default:
			lines = append(lines, cardRow(helpStyle.Render("No second window reported."), inner, borderStyle))
		}
		lines = append(lines, cardRow(tokensRow(report, inner, now), inner, borderStyle))
	}
	note := noteRow(report, inner)
	if report.ID == "opencode" && report.Error == "" && len(report.Models) > 0 {
		note = helpStyle.Render("Enter for model speeds")
	}
	lines = append(lines, cardRow(note, inner, borderStyle))
	lines = append(lines, borderStyle.Render("╰"+strings.Repeat("─", width-2)+"╯"))
	return strings.Join(lines, "\n")
}

func cardRow(content string, inner int, border lipgloss.Style) string {
	return border.Render("│") + " " + format.PadRight(content, inner) + " " + border.Render("│")
}

func tokenWindowRow(window usage.Window, inner int) string {
	label := window.Label
	counters := format.Tokens(window.Tokens.Total()) + " tokens  " + format.TokenReadWrite(window.Tokens)
	if lipgloss.Width(label)+lipgloss.Width(counters)+1 > inner {
		counters = format.TokenReadWrite(window.Tokens)
	}
	if lipgloss.Width(label)+lipgloss.Width(counters)+1 > inner {
		counters = fmt.Sprintf("R %s W %s", format.Tokens(window.Tokens.Read()), format.Tokens(window.Tokens.Written()))
	}
	return format.JoinBetween(helpStyle.Render(label), counters, inner)
}

func windowRow(window usage.Window, inner int, now time.Time) string {
	labelWidth, valueWidth, detailWidth := 12, 8, 12
	switch {
	case inner < 40:
		labelWidth, valueWidth, detailWidth = 6, 6, 0
	case inner < 52:
		labelWidth, valueWidth, detailWidth = 9, 7, 9
	}

	label := format.Truncate(window.Label+" "+window.Name, labelWidth)
	value := format.WindowValue(window)
	detail := format.WindowDetail(window, now)
	barWidth := inner - labelWidth - valueWidth - detailWidth - 3
	if detailWidth == 0 {
		barWidth = inner - labelWidth - valueWidth - 2
	}
	filled, empty := format.Gauge(window.Percent, max(0, barWidth))

	labelColor := theme.FgDim
	switch window.ID {
	case "session":
		labelColor = theme.Blue
	case "weekly":
		labelColor = theme.Purple
	case "daily":
		labelColor = theme.Cyan
	}
	labelStyle := lipgloss.NewStyle().Foreground(labelColor)
	valueStyle := lipgloss.NewStyle().Foreground(theme.Fg)
	if window.HasPercent() {
		valueStyle = valueStyle.Foreground(theme.PercentColor(window.Percent)).Bold(true)
	}
	detailStyle := lipgloss.NewStyle().Foreground(theme.Comment)
	if window.Stale {
		detailStyle = detailStyle.Foreground(theme.Yellow)
		detail = "~" + detail
	}

	content := labelStyle.Render(format.PadRight(label, labelWidth)) + " "
	if barWidth > 0 {
		content += lipgloss.NewStyle().Foreground(theme.PercentColor(window.Percent)).Render(filled)
		content += lipgloss.NewStyle().Foreground(theme.Border).Render(empty) + " "
	}
	content += valueStyle.Render(format.PadLeft(value, valueWidth))
	if detailWidth > 0 {
		content += " " + detailStyle.Render(format.PadRight(detail, detailWidth))
	}
	return content
}

func tokensRow(report usage.Report, inner int, now time.Time) string {
	left := tokenLine(report.SessionTokens)
	if left == "" {
		for _, window := range report.Windows {
			if !window.Tokens.Empty() {
				left = tokenLine(window.Tokens)
				break
			}
		}
	}
	if left == "" {
		left = "no token accounting"
	}
	left = "5h " + left
	right := format.Ago(report.UpdatedAt, now)
	if report.Error != "" {
		right = "!"
	}
	style := helpStyle
	if report.Error != "" {
		style = errorStyle
	}
	return format.JoinBetween(style.Render(left), style.Render(right), inner)
}

func tokenLine(tokens usage.Tokens) string {
	if tokens.Empty() {
		return ""
	}
	parts := []string{
		"in " + format.Tokens(tokens.Input),
		"out " + format.Tokens(tokens.Output),
	}
	if tokens.Reasoning > 0 {
		parts = append(parts, "think "+format.Tokens(tokens.Reasoning))
	}
	if tokens.CacheRead > 0 {
		parts = append(parts, "cache "+format.Tokens(tokens.CacheRead))
	}
	return strings.Join(parts, " · ")
}

func noteRow(report usage.Report, inner int) string {
	text := report.Note
	style := helpStyle
	if report.Error != "" {
		text = report.Error
		style = errorStyle
	}
	if text == "" {
		text = report.Source
	}
	return style.Render(format.Truncate(text, inner))
}

func reportStatus(report usage.Report) string {
	switch {
	case report.Error != "" && !report.HasUsage():
		return "ERROR"
	case report.Stale:
		return "STALE"
	}
	switch report.Status {
	case usage.StatusLive:
		return "LIVE"
	case usage.StatusPartial:
		return "LOCAL"
	case usage.StatusNoData:
		return "NO DATA"
	case usage.StatusError:
		return "ERROR"
	default:
		return strings.ToUpper(string(report.Status))
	}
}

func reportStatusColor(report usage.Report) color.Color {
	switch {
	case report.Error != "" && !report.HasUsage():
		return theme.Red
	case report.Stale:
		return theme.Yellow
	}
	switch report.Status {
	case usage.StatusLive:
		return theme.Green
	case usage.StatusPartial:
		return theme.Yellow
	case usage.StatusNoData:
		return theme.Comment
	default:
		return theme.Red
	}
}

func (m Model) detailView(width, height int) string {
	report := m.current()
	if report == nil {
		return m.dashboardView(width, height)
	}
	inner := width - 4
	border := selectedBorderStyle
	title := strings.ToUpper(report.Name)
	if report.Vendor != "" && !strings.EqualFold(report.Vendor, report.Name) {
		title += " · " + report.Vendor
	}
	status := reportStatus(*report)
	statusStyle := lipgloss.NewStyle().Foreground(reportStatusColor(*report)).Bold(true)
	fill := width - 8 - lipgloss.Width(title) - lipgloss.Width(status)
	if fill < 2 {
		fill = 2
	}
	now := m.now()
	lines := []string{
		border.Render("╭─ ") + cardTitleStyle.Render(format.Truncate(title, width-12)) +
			border.Render(" "+strings.Repeat("─", fill)+" ") + statusStyle.Render(status) +
			border.Render(" ─╮"),
	}
	total, hasTotal := report.Window("all_time")
	for _, window := range report.Windows {
		if hasTotal {
			lines = append(lines, cardRow(tokenWindowRow(window, inner), inner, border))
		} else {
			lines = append(lines, cardRow(windowRow(window, inner, now), inner, border))
		}
	}
	if hasTotal {
		if !total.Tokens.Empty() {
			for _, part := range wrapText(format.TokenBreakdown(total.Tokens), inner) {
				lines = append(lines, cardRow(helpStyle.Render(part), inner, border))
			}
		}
	} else {
		var local []string
		if !report.SessionTokens.Empty() {
			local = append(local, "5h "+tokenLine(report.SessionTokens))
		}
		if !report.WeeklyTokens.Empty() {
			local = append(local, "7d "+tokenLine(report.WeeklyTokens))
		}
		if len(local) > 0 {
			lines = append(lines, cardRow(helpStyle.Render("local tokens  ·  "+strings.Join(local, "  ·  ")), inner, border))
		}
	}
	for _, detail := range []struct{ label, value string }{
		{"plan", report.Plan},
		{"source", report.Source},
		{"note", report.Note},
	} {
		for _, part := range wrapText(detail.value, inner-10) {
			lines = append(lines, cardRow(helpStyle.Render(detail.label+"  "+part), inner, border))
		}
	}
	if report.Error != "" {
		for _, part := range wrapText(report.Error, inner-8) {
			lines = append(lines, cardRow(errorStyle.Render("error  "+part), inner, border))
		}
	}
	lines = append(lines, cardRow("", inner, border))
	lines = append(lines, cardRow(cardTitleStyle.Render("MODELS · "+strconv.Itoa(len(report.Models))), inner, border))
	openCode := report.ID == "opencode"
	rowsPerModel := 1
	if openCode {
		rowsPerModel = 2
	} else {
		lines = append(lines, cardRow(modelHeader(inner), inner, border))
	}

	budget := height - len(lines) - 1
	if budget < 1 {
		budget = 1
	}
	if len(report.Models) == 0 {
		lines = append(lines, cardRow(helpStyle.Render("No per-model token breakdown available."), inner, border))
	} else {
		shown := min(len(report.Models), budget/rowsPerModel)
		if shown < len(report.Models) {
			shown = (budget - 1) / rowsPerModel
		}
		for _, model := range report.Models[:shown] {
			if openCode {
				name := model.Provider + "/" + model.Model
				rate := format.TokenRate(model.TokensPerSecond)
				summary := fmt.Sprintf("%s · %d req", rate, model.Requests)
				if lipgloss.Width(name)+lipgloss.Width(summary)+1 > inner {
					summary = rate
				}
				lines = append(lines, cardRow(format.JoinBetween(name, summary, inner), inner, border))
				lines = append(lines, cardRow(format.TokenReadWrite(model.Tokens), inner, border))
			} else {
				lines = append(lines, cardRow(modelRow(model, inner, now), inner, border))
			}
		}
		if shown < len(report.Models) {
			lines = append(lines, cardRow(helpStyle.Render(fmt.Sprintf("… %d more models", len(report.Models)-shown)), inner, border))
		}
	}
	lines = append(lines, border.Render("╰"+strings.Repeat("─", width-2)+"╯"))
	return strings.Join(lines, "\n")
}

// wrapText splits text into lines of at most width characters, breaking on
// spaces where possible. It returns a single empty string for empty input.
func wrapText(text string, width int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if width < 8 {
		width = 8
	}
	var lines []string
	for len(text) > width {
		cut := strings.LastIndex(text[:width], " ")
		if cut < width/2 {
			cut = width
		}
		lines = append(lines, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	if text != "" {
		lines = append(lines, text)
	}
	return lines
}

func modelHeader(inner int) string {
	modelWidth := max(8, inner-36)
	return helpStyle.Render(format.PadRight("MODEL", modelWidth) +
		format.PadLeft("REQ", 4) + " " +
		format.PadLeft("IN", 6) + " " +
		format.PadLeft("OUT", 6) + " " +
		format.PadLeft("CACHE", 7) + " " +
		format.PadLeft("LAST", 8))
}

func modelRow(model usage.ModelUsage, inner int, now time.Time) string {
	name := model.Model
	if model.Provider != "" {
		name = model.Provider + "/" + name
	}
	modelWidth := max(8, inner-36)
	return format.PadRight(format.Truncate(name, modelWidth), modelWidth) +
		format.PadLeft(fmt.Sprintf("%d", model.Requests), 4) + " " +
		format.PadLeft(format.Tokens(model.Tokens.Input), 6) + " " +
		format.PadLeft(format.Tokens(model.Tokens.Output), 6) + " " +
		format.PadLeft(format.Tokens(model.Tokens.CacheRead), 7) + " " +
		format.PadLeft(format.Ago(model.LastUsed, now), 8)
}

func (m Model) helpView(width, height int) string {
	boxWidth := min(width, 88)
	inner := boxWidth - 4
	rows := []string{
		cardTitleStyle.Render("KEYS"),
		keyStyle.Render("↑/k ↓/j") + helpStyle.Render("   move selection"),
		keyStyle.Render("enter") + helpStyle.Render("     open provider detail"),
		keyStyle.Render("tab") + helpStyle.Render("       next provider"),
		keyStyle.Render("1–5") + helpStyle.Render("       jump to provider"),
		keyStyle.Render("r") + helpStyle.Render("         refresh now"),
		keyStyle.Render("?") + helpStyle.Render("         close help"),
		keyStyle.Render("q") + helpStyle.Render("         quit"),
		"",
		cardTitleStyle.Render("DATA SOURCES"),
		helpStyle.Render("Codex     ChatGPT usage endpoint · ~/.codex/sessions"),
		helpStyle.Render("Claude    OAuth usage endpoint · ~/.claude/projects"),
		helpStyle.Render("Gemini    Cloud Code quotas · ~/.gemini/tmp"),
		helpStyle.Render("OpenCode  ~/.local/share/opencode/opencode.db (local models)"),
		helpStyle.Render("DeepSeek  ~/.dsh/storages/session_projcache (Harness)"),
		"",
		helpStyle.Render("Claude and Gemini endpoints are undocumented and may rate-limit."),
	}
	lines := []string{cardBorderStyle.Render("╭─ ") + cardTitleStyle.Render("HELP") +
		cardBorderStyle.Render(" "+strings.Repeat("─", boxWidth-11)+" ─╮")}
	for _, row := range rows {
		lines = append(lines, cardRow(row, inner, cardBorderStyle))
	}
	lines = append(lines, cardBorderStyle.Render("╰"+strings.Repeat("─", boxWidth-2)+"╯"))
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, strings.Join(lines, "\n"))
}

func fitHeight(content string, height int) string {
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		return strings.Join(lines[:height], "\n")
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

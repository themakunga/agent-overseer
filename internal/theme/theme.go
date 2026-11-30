// Package theme exposes the Tokyo Night Storm palette used by the interface.
package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// Tokyo Night Storm palette.
var (
	Bg        = lipgloss.Color("#1f2335")
	BgCard    = lipgloss.Color("#24283b")
	BgOverlay = lipgloss.Color("#292e42")
	Fg        = lipgloss.Color("#c0caf5")
	FgDim     = lipgloss.Color("#a9b1d6")
	Comment   = lipgloss.Color("#565f89")
	Border    = lipgloss.Color("#3b4261")
	Blue      = lipgloss.Color("#7aa2f7")
	Cyan      = lipgloss.Color("#7dcfff")
	Purple    = lipgloss.Color("#bb9af7")
	Green     = lipgloss.Color("#9ece6a")
	Teal      = lipgloss.Color("#73daca")
	Yellow    = lipgloss.Color("#e0af68")
	Orange    = lipgloss.Color("#ff9e64")
	Red       = lipgloss.Color("#f7768e")
	Magenta   = lipgloss.Color("#ff007c")
)

// PercentColor returns the semantic color for a usage percentage. Unknown
// percentages use the neutral accent.
func PercentColor(percent float64) color.Color {
	switch {
	case percent < 0:
		return Blue
	case percent >= 90:
		return Red
	case percent >= 75:
		return Orange
	case percent >= 50:
		return Yellow
	default:
		return Green
	}
}

// StatusColor returns the semantic color for a report status.
func StatusColor(status string) color.Color {
	switch status {
	case "live":
		return Green
	case "partial":
		return Yellow
	case "no_data":
		return Comment
	case "error":
		return Red
	default:
		return FgDim
	}
}

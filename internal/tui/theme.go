package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Palette, derived from a Tokyo Night base. Every colour is adaptive so the UI
// stays readable on a light terminal as well as a dark one.
var (
	colAccent  = lipgloss.AdaptiveColor{Light: "#3d59a1", Dark: "#7aa2f7"}
	colGreen   = lipgloss.AdaptiveColor{Light: "#33635c", Dark: "#9ece6a"}
	colRed     = lipgloss.AdaptiveColor{Light: "#8c4351", Dark: "#f7768e"}
	colYellow  = lipgloss.AdaptiveColor{Light: "#8f5e15", Dark: "#e0af68"}
	colMuted   = lipgloss.AdaptiveColor{Light: "#6b7089", Dark: "#565f89"}
	colText    = lipgloss.AdaptiveColor{Light: "#343b58", Dark: "#c0caf5"}
	colBorder  = lipgloss.AdaptiveColor{Light: "#c4c8da", Dark: "#3b4261"}
	colSelBg   = lipgloss.AdaptiveColor{Light: "#d7dbf0", Dark: "#2f3b63"}
	colBadgeBg = lipgloss.AdaptiveColor{Light: "#e3e6f0", Dark: "#292e42"}
	colOnBg    = lipgloss.AdaptiveColor{Light: "#d9e8c6", Dark: "#25352a"}
	colOffBg   = lipgloss.AdaptiveColor{Light: "#f2d6da", Dark: "#3a2531"}
	colErrBg   = lipgloss.AdaptiveColor{Light: "#f2d6da", Dark: "#3d2531"}
)

var (
	brandStyle    = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	titleStyle    = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	textStyle     = lipgloss.NewStyle().Foreground(colText)
	strongStyle   = lipgloss.NewStyle().Foreground(colText).Bold(true)
	mutedStyle    = lipgloss.NewStyle().Foreground(colMuted)
	okStyle       = lipgloss.NewStyle().Foreground(colGreen)
	offStyle      = lipgloss.NewStyle().Foreground(colRed)
	warnStyle     = lipgloss.NewStyle().Foreground(colYellow)
	ruleStyle     = lipgloss.NewStyle().Foreground(colBorder)
	selectedStyle = lipgloss.NewStyle().Foreground(colText).Background(colSelBg)
	accentBar     = lipgloss.NewStyle().Foreground(colAccent)
	badgeStyle    = lipgloss.NewStyle().Foreground(colMuted).Background(colBadgeBg)

	paneStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorder)
	paneActiveStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent)
	paneTitleStyle     = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	paneTitleIdleStyle = lipgloss.NewStyle().Foreground(colMuted).Bold(true)

	keycapStyle = lipgloss.NewStyle().
			Foreground(colText).
			Background(colBadgeBg).
			Padding(0, 1)

	pillOnStyle  = lipgloss.NewStyle().Foreground(colGreen).Background(colOnBg).Padding(0, 1)
	pillOffStyle = lipgloss.NewStyle().Foreground(colRed).Background(colOffBg).Padding(0, 1)
	pillNeutral  = lipgloss.NewStyle().Foreground(colMuted).Background(colBadgeBg).Padding(0, 1)
	statusOK     = lipgloss.NewStyle().Foreground(colGreen).Background(colOnBg).Padding(0, 1)
	statusErr    = lipgloss.NewStyle().Foreground(colYellow).Background(colErrBg).Padding(0, 1)
)

// fit truncates or pads a plain string to exactly w cells (runes).
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) > w {
		if w == 1 {
			return string(r[:1])
		}
		return string(r[:w-1]) + "…"
	}
	return s + strings.Repeat(" ", w-len(r))
}

// truncShort cuts a plain string to w cells without padding.
func truncShort(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if len([]rune(s)) <= w {
		return s
	}
	return strings.TrimRight(fit(s, w), " ")
}

func space(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

// Package tui is the interactive front-end: a three-pane browser for sources,
// skills and a rendered preview, with lazygit-style keys.
package tui

import (
	tea "github.com/charmbracelet/bubbletea"

	"skillmanager/internal/app"
)

// Run starts the interactive program and returns when it exits.
func Run(a *app.App) error {
	p := tea.NewProgram(New(a), tea.WithAltScreen())
	_, err := p.Run()
	return err
}

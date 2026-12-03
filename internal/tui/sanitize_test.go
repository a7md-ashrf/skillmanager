package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPreviewSubtitleSanitizesName(t *testing.T) {
	a, _ := testApp(t)
	a.Cat.Sources[0].Skills[0].Name = "\x1b]52;c;Zm9v\x07evil"
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 32})
	m.focus = focusSkills
	m.skillAt = 0
	m.refreshPreview()
	out := m.View()
	if strings.Contains(out, "]52;") || strings.Contains(out, "\x07") {
		t.Fatalf("raw OSC reached the preview subtitle")
	}
}

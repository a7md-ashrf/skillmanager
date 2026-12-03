package tui

import (
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Commands must not mutate the shared catalog while View reads it. Catalog
// changes happen only in Update on the UI goroutine.
func TestToggleCmdDoesNotMutateCatalogWhileRendering(t *testing.T) {
	a, _ := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.focus = focusSkills
	m.skillAt = 0
	m.refreshSkills()

	sk, ok := m.selectedSkill()
	if !ok {
		t.Fatal("no skill selected")
	}
	beforeSkills := len(a.Cat.Skills())
	beforeEnabled := a.Cat.Stats.Enabled
	cmd := m.toggleCmd(sk, []string{"claude-code"})

	var wg sync.WaitGroup
	var msg tea.Msg
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = m.View()
		}
	}()
	go func() {
		defer wg.Done()
		msg = cmd()
	}()
	wg.Wait()

	if got := len(a.Cat.Skills()); got != beforeSkills {
		t.Fatalf("command changed catalog skills before Update: %d -> %d", beforeSkills, got)
	}
	if got := a.Cat.Stats.Enabled; got != beforeEnabled {
		t.Fatalf("command changed catalog stats before Update: %d -> %d", beforeEnabled, got)
	}
	if _, ok := msg.(toggleMsg); !ok {
		t.Fatalf("command returned %T, want toggleMsg", msg)
	}
	m.Update(msg)
}

func TestReloadBuildsSnapshotOffUIPathAndSwapsInUpdate(t *testing.T) {
	a, _ := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	old := m.app

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd == nil {
		t.Fatal("r returned no reload command")
	}
	msg := cmd()
	if m.app != old {
		t.Fatal("command swapped app before Update")
	}
	m.Update(msg)
	if m.app == old {
		t.Fatal("Update did not swap in the fresh app")
	}
}

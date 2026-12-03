package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"skillmanager/internal/app"
	"skillmanager/internal/catalog"
	"skillmanager/internal/config"
	"skillmanager/internal/fsx"
	"skillmanager/internal/icons"
	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
	"skillmanager/internal/toggle"
)

// testApp builds a self-contained home with two user-scope skills.
func testApp(t *testing.T) (*app.App, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	src := filepath.Join(home, ".claude", "skills")
	names := []string{"alpha", "beta"}
	var skills []skill.Skill
	for _, name := range names {
		dir := filepath.Join(src, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: " + name + " does things\n---\n\n# " + name + "\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		skills = append(skills, skill.Skill{
			Name:        name,
			Description: name + " does things",
			Dir:         dir,
			Entry:       filepath.Join(dir, "SKILL.md"),
			SourceKey:   skill.SourceKey(skill.ScopeUser, src),
			Provider:    "claude-code",
			Scope:       skill.ScopeUser,
			Enabled:     true,
			Files:       1,
		})
	}

	cfg := config.Default()
	cfg.HomeScanDepth = 0
	cfg.ProjectRoots = nil

	stateDir := filepath.Join(home, ".local", "state", "skillmanager")
	jr, err := journal.Open(filepath.Join(stateDir, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}

	cat := catalog.Catalog{Home: home}
	cat.Sources = []catalog.Source{{
		Key:          skill.SourceKey(skill.ScopeUser, src),
		Provider:     "claude-code",
		ProviderName: "Claude Code",
		Scope:        skill.ScopeUser,
		Path:         src,
		Display:      "~/.claude/skills",
		Agents:       []string{"claude-code"},
		Icon:         "claude",
		Skills:       skills,
	}}
	cat.Finalize(jr.All())

	a := &app.App{
		Cfg:     cfg,
		Cat:     cat,
		Journal: jr,
		Toggler: toggle.New(fsx.New(), jr, filepath.Join(stateDir, "disabled")),
		Icons:   icons.New("ascii"),
		FS:      fsx.New(),
	}
	return a, home
}

func key(t *testing.T, m *Model, k string) *Model {
	t.Helper()
	var msg tea.KeyMsg
	switch k {
	case "tab":
		msg = tea.KeyMsg{Type: tea.KeyTab}
	case "space":
		msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	case "esc":
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	default:
		msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
	}
	_, cmd := m.Update(msg)
	if cmd != nil {
		if next := cmd(); next != nil {
			m.Update(next)
		}
	}
	return m
}

func TestViewFitsEveryTerminalSize(t *testing.T) {
	// Both glyph sets are checked: a Nerd Font glyph that the terminal counts
	// as two cells would otherwise only break on the machine that uses one.
	for _, mode := range []string{"ascii", "nerd"} {
		a, _ := testApp(t)
		a.Icons = icons.New(mode)
		for _, size := range [][2]int{{80, 24}, {110, 36}, {60, 20}, {140, 45}, {40, 12}} {
			m := New(a)
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			lines := strings.Split(m.View(), "\n")
			if len(lines) > size[1] {
				t.Fatalf("%s %dx%d: rendered %d lines", mode, size[0], size[1], len(lines))
			}
			for i, line := range lines {
				if w := lipgloss.Width(line); w > size[0] {
					t.Fatalf("%s %dx%d: line %d is %d cells wide: %q", mode, size[0], size[1], i, w, line)
				}
			}
		}
	}
}

func TestNavigationTogglesAndUndoes(t *testing.T) {
	a, home := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	if len(m.tree) != 2 {
		t.Fatalf("expected scope + source nodes, got %d", len(m.tree))
	}
	if len(m.skills) != 2 {
		t.Fatalf("expected both skills under the scope, got %d", len(m.skills))
	}

	m = key(t, m, "tab")
	if m.focus != focusSkills {
		t.Fatal("tab did not focus the skill list")
	}
	m = key(t, m, "j")
	if m.skillAt != 1 {
		t.Fatalf("j did not move the cursor: skillAt=%d", m.skillAt)
	}
	sk, _ := m.selectedSkill()
	if sk.Name != "beta" {
		t.Fatalf("expected beta under the cursor, got %q", sk.Name)
	}

	m = key(t, m, "space")
	demo := filepath.Join(home, ".claude", "skills", "beta")
	if fsx.Exists(fsx.New(), demo) {
		t.Fatal("space did not move the skill out of its source")
	}
	if len(a.Journal.All()) != 1 {
		t.Fatalf("journal should hold one entry, has %d", len(a.Journal.All()))
	}
	if got := m.skills[1]; got.Enabled {
		t.Fatal("catalog still marks the skill enabled after toggling")
	}
	if !strings.Contains(m.status, "disabled beta") {
		t.Fatalf("unexpected status: %q", m.status)
	}
	if !strings.Contains(m.status, "affects") {
		t.Fatalf("status pill missing affected agents: %q", m.status)
	}

	m = key(t, m, "u")
	if !fsx.Exists(fsx.New(), demo) {
		t.Fatal("undo did not restore the skill")
	}
	if len(a.Journal.All()) != 0 {
		t.Fatal("journal not cleared after undo")
	}
}

// Toggling must not grow the catalog: Finalize re-attaches the journal entry on
// every toggle, and it used to append a second row for the same skill.
func TestToggleKeepsOneRowPerSkill(t *testing.T) {
	a, _ := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = key(t, m, "tab")

	m = key(t, m, "space") // disable alpha
	if got := len(a.Cat.Sources[0].Skills); got != 2 {
		t.Fatalf("disabling duplicated the row: %d skills in the source", got)
	}
	if a.Cat.Stats.Skills != 2 || a.Cat.Stats.Enabled != 1 || a.Cat.Stats.Disabled != 1 {
		t.Fatalf("stats drifted after disable: %+v", a.Cat.Stats)
	}
	if len(m.skills) != 2 {
		t.Fatalf("list grew to %d rows after disable", len(m.skills))
	}

	m = key(t, m, "space") // enable it again
	if got := len(a.Cat.Sources[0].Skills); got != 2 {
		t.Fatalf("enabling duplicated the row: %d skills in the source", got)
	}
	if a.Cat.Stats.Enabled != 2 || a.Cat.Stats.Disabled != 0 {
		t.Fatalf("stats drifted after enable: %+v", a.Cat.Stats)
	}
	for _, sk := range m.skills {
		if !sk.Enabled {
			t.Fatalf("%s stayed disabled in the list after enabling", sk.Name)
		}
	}
}

// The program paints its own canvas: the frame must cover every cell of the
// terminal, and the background must survive nested style resets (pills, the
// selected row, glamour's markdown) instead of falling back to the terminal's.
func TestViewPaintsFullBlackCanvas(t *testing.T) {
	a, _ := testApp(t)
	for _, help := range []bool{false, true} {
		m := New(a)
		m.Update(tea.WindowSizeMsg{Width: 90, Height: 22})
		m.help = help
		lines := strings.Split(m.View(), "\n")
		if len(lines) != 22 {
			t.Fatalf("help=%v: frame has %d lines, want 22", help, len(lines))
		}
		for i, line := range lines {
			if !strings.HasPrefix(line, blackBG) {
				t.Fatalf("help=%v: line %d does not start on the canvas: %q", help, i, line)
			}
			if w := lipgloss.Width(line); w != 90 {
				t.Fatalf("help=%v: line %d is %d cells, want 90", help, i, w)
			}
			stripped := strings.ReplaceAll(line, "\x1b[0m"+blackBG, "")
			if strings.Contains(stripped, "\x1b[0m") {
				t.Fatalf("help=%v: line %d drops the background after a reset: %q", help, i, line)
			}
		}
	}
}

func TestEscapeQuitsButClearsTheFilterFirst(t *testing.T) {
	a, _ := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("esc returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("esc returned %T, want tea.QuitMsg", cmd())
	}

	// While typing a filter, esc cancels the query instead of exiting.
	m = key(t, m, "/")
	m.filter.SetValue("beta")
	m.refreshSkills()
	m = key(t, m, "esc")
	if m.filtering {
		t.Fatal("esc did not leave the filter box")
	}
	if m.filter.Value() != "" {
		t.Fatalf("esc left the query behind: %q", m.filter.Value())
	}
	if len(m.skills) != 2 {
		t.Fatalf("clearing the filter did not restore the list: %d skills", len(m.skills))
	}
}

// A snapshot from the scan cache must say so, and how old it is, so the user
// knows `r` has something to refresh.
func TestHeaderShowsTheCacheAge(t *testing.T) {
	a, _ := testApp(t)
	a.Cat.Cached = true
	a.Cat.ScannedAt = time.Now().Add(-3 * time.Hour)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 30})
	if !strings.Contains(m.View(), "cached 3h ago") {
		t.Fatalf("header does not show the cache age:\n%s", m.View())
	}
}

func TestFilterNarrowsTheList(t *testing.T) {
	a, _ := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = key(t, m, "tab")
	m.filter.SetValue("beta")
	m.refreshSkills()
	if len(m.skills) != 1 || m.skills[0].Name != "beta" {
		t.Fatalf("filter did not narrow to beta: %+v", m.skills)
	}
}

func TestCollapseHidesChildSources(t *testing.T) {
	a, _ := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	before := len(m.tree)
	m = key(t, m, "h")
	if len(m.tree) >= before {
		t.Fatalf("collapse did not hide children: %d -> %d", before, len(m.tree))
	}
	m = key(t, m, "l")
	if len(m.tree) != before {
		t.Fatalf("expand did not restore children: %d -> %d", before, len(m.tree))
	}
}

// The TUI must reload the journal before toggling: an external writer's entry
// is not lost, and state is re-derived.
func TestTUIStoreReloadsBeforeMutation(t *testing.T) {
	a, home := testApp(t)
	m := New(a)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	// An external CLI toggles `beta` while the TUI is open.
	external, err := app.LoadFresh(a.Cfg)
	if err != nil {
		t.Fatal(err)
	}
	var beta skill.Skill
	for _, sk := range external.Cat.Skills() {
		if sk.Name == "beta" {
			beta = sk
		}
	}
	if _, err := external.Toggler.Disable(beta); err != nil {
		t.Fatal(err)
	}

	// Now the TUI disables `alpha`. It must NOT clobber beta's external entry.
	m = key(t, m, "tab")
	// move to alpha
	m.skillAt = 0
	m.refreshSkills()
	m = key(t, m, "space")

	names := map[string]bool{}
	for _, e := range a.Journal.All() {
		names[e.SkillName] = true
	}
	if !names["beta"] {
		t.Fatalf("external entry lost: %+v", a.Journal.All())
	}
	if !names["alpha"] {
		t.Fatalf("tui toggle missing: %+v", a.Journal.All())
	}
	_ = home
}

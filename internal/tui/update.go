package tui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"skillmanager/internal/app"
	"skillmanager/internal/catalog"
	"skillmanager/internal/config"
	"skillmanager/internal/journal"
	"skillmanager/internal/sanitize"
	"skillmanager/internal/skill"
)

type toggleMsg struct {
	skill    skill.Skill
	entry    journal.Entry
	disabled bool
	agents   []string // affected agents for the status pill
	err      error
}

type undoMsg struct {
	err       error
	app       *app.App
	reloadErr error
}

type bulkMsg struct {
	changed   int
	err       error
	app       *app.App
	reloadErr error
}

// reloadMsg carries a freshly built catalog snapshot back to the UI goroutine.
// Commands never mutate m.app.Cat; Update swaps m.app atomically.
type reloadMsg struct {
	app *app.App
	err error
}

func reloadCmd(cfg config.Config) tea.Cmd {
	return func() tea.Msg {
		a, err := app.LoadFresh(cfg)
		return reloadMsg{app: a, err: err}
	}
}

type externalMsg struct {
	label string
	err   error
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case toggleMsg:
		if msg.err != nil {
			m.setStatus(msg.err.Error(), false)
			return m, nil
		}
		if msg.disabled {
			m.undo = m.pushUndo(undoOp{skill: msg.skill, entry: msg.entry, wasDisable: true})
			m.applyToggle(msg.skill, msg.entry, true)
			m.setStatus(toggleStatus("disabled", msg.skill.Name, msg.agents), true)
			return m, nil
		}
		reenable := msg.skill
		reenable.Enabled = true
		reenable.Disabled = nil
		m.undo = m.pushUndo(undoOp{skill: reenable, entry: msg.entry, wasDisable: false})
		m.applyToggle(msg.skill, msg.entry, false)
		m.setStatus(toggleStatus("enabled", msg.skill.Name, msg.agents), true)
		return m, nil

	case undoMsg:
		if msg.err != nil {
			m.setStatus("undo failed: "+msg.err.Error(), false)
			return m, nil
		}
		if msg.app != nil {
			m.swapApp(msg.app)
		}
		m.rebuild()
		m.setStatus("undone", true)
		if msg.reloadErr != nil {
			m.setStatus("undone, but rescan failed: "+msg.reloadErr.Error(), false)
		}
		return m, nil

	case bulkMsg:
		if msg.err != nil {
			m.setStatus(msg.err.Error(), false)
			return m, nil
		}
		// A bulk change cannot be replayed as one step, so a later `u` would
		// undo an unrelated earlier toggle.
		m.undo = nil
		if msg.app != nil {
			m.swapApp(msg.app)
		}
		m.rebuild()
		m.setStatus(fmt.Sprintf("disabled %d skills", msg.changed), msg.changed > 0)
		if msg.reloadErr != nil {
			m.setStatus(fmt.Sprintf("disabled %d skills, but rescan failed: %v", msg.changed, msg.reloadErr), false)
		}
		return m, nil

	case reloadMsg:
		if msg.err != nil {
			m.setStatus("rescan failed: "+msg.err.Error(), false)
			return m, nil
		}
		m.swapApp(msg.app)
		m.rebuild()
		m.setStatus(fmt.Sprintf("rescanned: %d skills in %dms", m.app.Cat.Stats.Skills, m.app.Cat.DurationMS), true)
		return m, nil

	case externalMsg:
		if msg.err != nil {
			m.setStatus(msg.label+": "+msg.err.Error(), false)
			return m, nil
		}
		m.previewFor = ""
		m.refreshPreview()
		m.setStatus(msg.label, true)
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.filtering {
		switch msg.String() {
		case "esc":
			m.filtering = false
			m.filter.SetValue("")
			m.filter.Blur()
			m.skillAt = 0
			m.refreshSkills()
			return m, nil
		case "enter":
			m.filtering = false
			m.filter.Blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.filter, cmd = m.filter.Update(msg)
		m.refreshSkills()
		m.refreshPreview()
		return m, cmd
	}
	// esc quits from anywhere except the filter box, where it clears the
	// query first — that is the one place a reflex esc must not exit.
	if msg.String() == "esc" {
		return m, tea.Quit
	}
	if m.help {
		m.help = false
		return m, nil
	}

	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "?":
		m.help = true
	case "tab":
		if m.focus == focusTree {
			m.focus = focusSkills
		} else {
			m.focus = focusTree
		}
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(1)
	case "g", "home":
		m.jumpTop()
	case "G", "end":
		m.jumpBottom()
	case "left", "h":
		if m.focus == focusSkills {
			m.focus = focusTree
		} else {
			m.toggleCollapse()
		}
	case "right", "l":
		if n, ok := m.selectedNode(); ok && m.focus == focusTree && (n.kind == nodeScope || n.kind == nodeProject) {
			m.collapsed[n.key] = false
			m.rebuild()
		} else {
			m.focus = focusSkills
		}
	case "enter":
		if m.focus == focusTree {
			m.focus = focusSkills
		} else {
			m.focus = focusTree
		}
	case " ", "x":
		return m.toggleSelected()
	case "a":
		return m.disableAllInView()
	case "u":
		return m.undoLast()
	case "r":
		m.setStatus("refreshing…", true)
		return m, reloadCmd(m.app.Cfg)
	case "/":
		m.filtering = true
		m.filter.Focus()
		return m, textinput.Blink
	case "e":
		return m.editSelected()
	case "o":
		return m.openSelected()
	}
	return m, nil
}

func (m *Model) moveCursor(delta int) {
	if m.focus == focusTree {
		m.moveTree(delta)
		return
	}
	m.moveSkill(delta)
}

func (m *Model) jumpTop() {
	if m.focus == focusTree {
		m.cursor = 0
		if len(m.tree) > 0 {
			m.selKey = m.tree[0].key
		}
		m.skillAt = 0
		m.refreshSkills()
		m.refreshPreview()
		return
	}
	m.skillAt = 0
	m.refreshPreview()
}

func (m *Model) jumpBottom() {
	if m.focus == focusTree {
		if len(m.tree) > 0 {
			m.cursor = len(m.tree) - 1
			m.selKey = m.tree[m.cursor].key
		}
		m.skillAt = 0
		m.refreshSkills()
		m.refreshPreview()
		return
	}
	if len(m.skills) > 0 {
		m.skillAt = len(m.skills) - 1
		m.refreshPreview()
	}
}

func (m *Model) readOnlySource(sourceKey string) bool {
	if s, ok := m.app.Cat.SourceByKey(sourceKey); ok {
		return s.ReadOnly
	}
	return false
}

func (m *Model) toggleSelected() (tea.Model, tea.Cmd) {
	sk, ok := m.selectedSkill()
	if !ok {
		m.setStatus("no skill under the cursor — move to a source or project", false)
		return m, nil
	}
	if sk.Enabled && m.readOnlySource(sk.SourceKey) {
		m.setStatus(sk.Name+" lives in a read-only directory", false)
		return m, nil
	}
	var agents []string
	if src, ok := m.app.Cat.SourceByKey(sk.SourceKey); ok {
		agents = catalog.Readers(src)
	}
	return m, m.toggleCmd(sk, agents)
}

func (m *Model) toggleCmd(sk skill.Skill, agents []string) tea.Cmd {
	tog := m.app.Toggler
	jr := m.app.Journal
	// The command does I/O and returns data only. Catalog mutation happens in
	// Update on the UI goroutine; commands never touch m.app.Cat.
	return func() tea.Msg {
		if sk.Enabled {
			entry, err := tog.Disable(sk)
			return toggleMsg{skill: sk, entry: entry, disabled: true, agents: agents, err: err}
		}
		if sk.Disabled == nil {
			return toggleMsg{skill: sk, err: fmt.Errorf("%s has no journal entry", sk.Name)}
		}
		entry, err := jr.Get(sk.Disabled.EntryID)
		if err != nil {
			return toggleMsg{skill: sk, err: err}
		}
		if err := tog.Enable(entry); err != nil {
			return toggleMsg{skill: sk, entry: entry, agents: agents, err: err}
		}
		return toggleMsg{skill: sk, entry: entry, disabled: false, agents: agents}
	}
}

func (m *Model) pushUndo(op undoOp) []undoOp {
	m.undo = append(m.undo, op)
	depth := m.app.Cfg.UndoDepth
	if depth <= 0 {
		depth = 50
	}
	if len(m.undo) > depth {
		m.undo = m.undo[len(m.undo)-depth:]
	}
	return m.undo
}

func toggleStatus(verb, name string, agents []string) string {
	base := verb + " " + sanitize.Line(name)
	if len(agents) > 0 {
		base += " — affects " + sanitize.Line(strings.Join(agents, ", "))
	}
	if verb == "disabled" {
		return base + " · restart the agent session to apply"
	}
	return base
}

// disableAllInView switches off every enabled skill currently listed. Enabling
// is deliberately not part of "a": a bulk enable needs a target to choose.
func (m *Model) disableAllInView() (tea.Model, tea.Cmd) {
	var targets []skill.Skill
	for _, sk := range m.skills {
		if sk.Enabled && !m.readOnlySource(sk.SourceKey) {
			targets = append(targets, sk)
		}
	}
	if len(targets) == 0 {
		m.setStatus("nothing to disable in view", false)
		return m, nil
	}
	tog := m.app.Toggler
	cfg := m.app.Cfg
	return m, func() tea.Msg {
		changed := 0
		for _, sk := range targets {
			if _, err := tog.Disable(sk); err == nil {
				changed++
			}
		}
		a, err := app.LoadFresh(cfg)
		return bulkMsg{changed: changed, app: a, reloadErr: err}
	}
}

func (m *Model) undoLast() (tea.Model, tea.Cmd) {
	if len(m.undo) == 0 {
		m.setStatus("nothing to undo", false)
		return m, nil
	}
	op := m.undo[len(m.undo)-1]
	m.undo = m.undo[:len(m.undo)-1]
	tog := m.app.Toggler
	cfg := m.app.Cfg
	return m, func() tea.Msg {
		var err error
		if op.wasDisable {
			err = tog.Enable(op.entry)
		} else {
			_, err = tog.Disable(op.skill)
		}
		if err != nil {
			return undoMsg{err: err}
		}
		a, reloadErr := app.LoadFresh(cfg)
		return undoMsg{app: a, reloadErr: reloadErr}
	}
}

func (m *Model) editSelected() (tea.Model, tea.Cmd) {
	sk, ok := m.selectedSkill()
	if !ok {
		m.setStatus("no skill selected", false)
		return m, nil
	}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = os.Getenv("VISUAL")
	}
	if editor == "" {
		editor = "vi"
	}
	path := previewPath(sk)
	cmd := exec.Command(editor, path)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		return externalMsg{label: "saved " + filepath.Base(path), err: err}
	})
}

func (m *Model) openSelected() (tea.Model, tea.Cmd) {
	sk, ok := m.selectedSkill()
	if !ok {
		return m, nil
	}
	dir := sk.Dir
	if !sk.Enabled && sk.Disabled != nil {
		dir = sk.Disabled.StorePath
	}
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	} else if runtime.GOOS == "windows" {
		opener = "explorer"
	}
	return m, func() tea.Msg {
		err := exec.Command(opener, dir).Start()
		return externalMsg{label: "opened " + dir, err: err}
	}
}

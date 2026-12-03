package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"skillmanager/internal/app"
	"skillmanager/internal/catalog"
	"skillmanager/internal/icons"
	"skillmanager/internal/journal"
	"skillmanager/internal/sanitize"
	"skillmanager/internal/skill"
)

type focusPane int

const (
	focusTree focusPane = iota
	focusSkills
)

type nodeKind int

const (
	nodeScope nodeKind = iota
	nodeProject
	nodeSource
)

// node is one line in the left tree.
type node struct {
	kind      nodeKind
	label     string
	detail    string
	icon      string
	key       string
	scope     skill.Scope
	project   string
	sourceKey string
	count     int
}

type undoOp struct {
	skill      skill.Skill
	entry      journal.Entry
	wasDisable bool
}

// Model is the whole TUI state.
type Model struct {
	app *app.App
	ic  icons.Set

	width  int
	height int

	focus   focusPane
	tree    []node
	cursor  int
	selKey  string
	skills  []skill.Skill
	skillAt int

	collapsed map[string]bool
	filter    textinput.Model
	filtering bool

	preview    string
	previewFor string

	status   string
	statusOK bool
	help     bool
	undo     []undoOp
}

// New builds the initial model from a loaded app.
func New(a *app.App) *Model {
	fi := textinput.New()
	fi.Placeholder = "filter skills…"
	fi.CharLimit = 64
	fi.Prompt = "/"

	m := &Model{
		app:       a,
		ic:        a.Icons,
		collapsed: map[string]bool{},
		filter:    fi,
	}
	m.rebuild()
	m.status = fmt.Sprintf("%d skills · %d on · %d off", a.Cat.Stats.Skills, a.Cat.Stats.Enabled, a.Cat.Stats.Disabled)
	m.statusOK = true
	return m
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

func countSkills(sources []catalog.Source) int {
	n := 0
	for _, s := range sources {
		n += len(s.Skills)
	}
	return n
}

func sourceNode(ic icons.Set, s catalog.Source) node {
	label := s.ProviderName
	if s.Unclaimed {
		label = "unclaimed"
	} else {
		label = sanitize.Line(label)
	}
	if catalog.Shared(s) {
		label += " ·shared" // disabling affects every agent reading this source
	}
	return node{
		kind:      nodeSource,
		label:     label,
		detail:    sanitize.Line(s.Display),
		icon:      ic.Get(s.Icon),
		key:       "source:" + s.Key,
		scope:     s.Scope,
		project:   s.Project,
		sourceKey: s.Key,
		count:     len(s.Skills),
	}
}

// rebuild recomputes the tree and the visible skill list, keeping the cursor on
// the same node where possible.
func (m *Model) rebuild() {
	prev := m.selKey
	m.tree = nil

	var userScope, adminScope, unclaimed []catalog.Source
	projectSources := map[string][]catalog.Source{}
	for _, s := range m.app.Cat.Sources {
		switch {
		case s.Unclaimed:
			unclaimed = append(unclaimed, s)
		case s.Scope == skill.ScopeProject && s.Project != "":
			projectSources[s.Project] = append(projectSources[s.Project], s)
		case s.Scope == skill.ScopeAdmin:
			adminScope = append(adminScope, s)
		case s.Project == "":
			userScope = append(userScope, s)
		}
	}

	addGroup := func(label, iconKey string, scope skill.Scope, sources []catalog.Source, key string) {
		if len(sources) == 0 {
			return
		}
		m.tree = append(m.tree, node{
			kind:  nodeScope,
			label: label,
			icon:  m.ic.Get(iconKey),
			key:   key,
			scope: scope,
			count: countSkills(sources),
		})
		if m.collapsed[key] {
			return
		}
		for _, s := range sources {
			m.tree = append(m.tree, sourceNode(m.ic, s))
		}
	}

	addGroup("User scope", "user", skill.ScopeUser, userScope, "scope:user")
	addGroup("Admin", "admin", skill.ScopeAdmin, adminScope, "scope:admin")
	addGroup("Unclaimed", "unclaimed", skill.ScopeUser, unclaimed, "group:unclaimed")

	for _, p := range m.app.Cat.Projects {
		sources := projectSources[p.Root]
		if len(sources) == 0 {
			continue
		}
		detail := p.Framework
		if detail == "" {
			detail = p.Language
		}
		key := "project:" + p.Root
		m.tree = append(m.tree, node{
			kind:    nodeProject,
			label:   sanitize.Line(p.Name),
			detail:  sanitize.Line(detail),
			icon:    m.ic.Get(p.Icon),
			key:     key,
			project: p.Root,
			count:   countSkills(sources),
		})
		if m.collapsed[key] {
			continue
		}
		for _, s := range sources {
			m.tree = append(m.tree, sourceNode(m.ic, s))
		}
	}

	m.selKey = ""
	for i, n := range m.tree {
		if n.key == prev {
			m.cursor = i
			m.selKey = prev
			break
		}
	}
	if m.cursor >= len(m.tree) {
		m.cursor = len(m.tree) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	if m.selKey == "" && len(m.tree) > 0 {
		m.selKey = m.tree[m.cursor].key
	}
	m.refreshSkills()
	m.refreshPreview()
}

// skillsFor returns the skills behind a tree node.
func (m *Model) skillsFor(n node) []skill.Skill {
	switch n.kind {
	case nodeSource:
		if s, ok := m.app.Cat.SourceByKey(n.sourceKey); ok {
			return s.Skills
		}
	case nodeProject:
		var out []skill.Skill
		for _, s := range m.app.Cat.Sources {
			if s.Project == n.project {
				out = append(out, s.Skills...)
			}
		}
		return out
	case nodeScope:
		var out []skill.Skill
		for _, s := range m.app.Cat.Sources {
			match := false
			switch n.key {
			case "group:unclaimed":
				match = s.Unclaimed
			case "scope:admin":
				match = s.Scope == skill.ScopeAdmin
			default:
				match = s.Scope == skill.ScopeUser && !s.Unclaimed && s.Project == ""
			}
			if match {
				out = append(out, s.Skills...)
			}
		}
		return out
	}
	return nil
}

func (m *Model) refreshSkills() {
	var skills []skill.Skill
	if m.cursor >= 0 && m.cursor < len(m.tree) {
		skills = m.skillsFor(m.tree[m.cursor])
	}
	if q := strings.TrimSpace(m.filter.Value()); q != "" {
		needle := strings.ToLower(q)
		kept := skills[:0:0]
		for _, sk := range skills {
			if strings.Contains(strings.ToLower(sk.Name), needle) ||
				strings.Contains(strings.ToLower(sk.Description), needle) {
				kept = append(kept, sk)
			}
		}
		skills = kept
	}
	m.skills = skills
	if m.skillAt >= len(m.skills) {
		m.skillAt = len(m.skills) - 1
	}
	if m.skillAt < 0 {
		m.skillAt = 0
	}
}

func (m *Model) selectedSkill() (skill.Skill, bool) {
	if m.skillAt < 0 || m.skillAt >= len(m.skills) {
		return skill.Skill{}, false
	}
	return m.skills[m.skillAt], true
}

func (m *Model) selectedNode() (node, bool) {
	if m.cursor < 0 || m.cursor >= len(m.tree) {
		return node{}, false
	}
	return m.tree[m.cursor], true
}

// previewPath is the SKILL.md to show, from the live tree or the quarantine.
func previewPath(sk skill.Skill) string {
	if !sk.Enabled && sk.Disabled != nil {
		if sk.IsFile {
			return sk.Disabled.StorePath
		}
		return filepath.Join(sk.Disabled.StorePath, "SKILL.md")
	}
	if sk.IsFile {
		return sk.Entry
	}
	return sk.Entry
}

func (m *Model) refreshPreview() {
	sk, ok := m.selectedSkill()
	if !ok {
		m.preview = mutedStyle.Render("no skill selected")
		m.previewFor = ""
		return
	}
	path := previewPath(sk)
	if path == m.previewFor {
		return
	}
	m.previewFor = path
	data, err := os.ReadFile(path)
	if err != nil {
		m.preview = mutedStyle.Render("cannot read " + path + ": " + err.Error())
		return
	}

	// Frontmatter drives the header; the body is what gets rendered.
	fm, body, parseErr := skill.ParseFrontmatter(data)
	if parseErr != nil && strings.TrimSpace(body) == "" {
		body = string(data)
	}
	var b strings.Builder
	b.WriteString("# " + sanitize.Line(sk.Name) + "\n\n")
	if fm.Description != "" {
		b.WriteString("> " + sanitize.Line(fm.Description) + "\n\n")
	}
	// Plain Markdown only: glamour renders the whole document, so a styled
	// string here would be escaped and printed literally.
	meta := []string{sk.Scope.Label(), sk.Provider}
	if !sk.Enabled {
		when := "disabled"
		if sk.Disabled != nil {
			when = "disabled " + sk.Disabled.DisabledAt.Local().Format("2006-01-02 15:04")
		}
		meta = append([]string{"**" + when + "**"}, meta...)
	}
	if sk.Files > 0 {
		unit := "files"
		if sk.Files == 1 {
			unit = "file"
		}
		meta = append(meta, fmt.Sprintf("%d %s", sk.Files, unit))
	}
	b.WriteString("_" + strings.Join(meta, " · ") + "_\n\n---\n\n")
	// Sanitize once in a shared helper: a shared skill cannot emit raw ESC
	// bytes or control sequences through the preview.
	b.WriteString(sanitize.Text(body))
	m.preview = b.String()
}

// applyToggle patches one skill in the in-memory catalog, so the UI updates
// instantly without a full rescan.
func (m *Model) applyToggle(sk skill.Skill, entry journal.Entry, disabled bool) {
	for i := range m.app.Cat.Sources {
		for j := range m.app.Cat.Sources[i].Skills {
			cur := &m.app.Cat.Sources[i].Skills[j]
			if cur.ID() != sk.ID() {
				continue
			}
			cur.Enabled = !disabled
			if disabled {
				cur.Disabled = &skill.Disabled{EntryID: entry.ID, StorePath: entry.StorePath, DisabledAt: entry.DisabledAt, State: entry.EffectiveState()}
			} else {
				cur.Disabled = nil
			}
		}
	}
	m.app.Cat.Finalize(m.app.Journal.All())
	m.rebuild()
}

func (m *Model) swapApp(a *app.App) {
	if a == nil {
		return
	}
	m.app = a
	m.ic = a.Icons
}

func (m *Model) setStatus(text string, ok bool) {
	m.status = sanitize.Line(text)
	m.statusOK = ok
}

func (m *Model) selectByKey(key string) {
	for i, n := range m.tree {
		if n.key == key {
			m.cursor = i
			m.selKey = key
			m.refreshSkills()
			return
		}
	}
}

func (m *Model) moveTree(delta int) {
	if len(m.tree) == 0 {
		return
	}
	m.cursor = clamp(m.cursor+delta, 0, len(m.tree)-1)
	m.selKey = m.tree[m.cursor].key
	m.skillAt = 0
	m.refreshSkills()
	m.refreshPreview()
}

func (m *Model) moveSkill(delta int) {
	if len(m.skills) == 0 {
		return
	}
	m.skillAt = clamp(m.skillAt+delta, 0, len(m.skills)-1)
	m.refreshPreview()
}

func (m *Model) toggleCollapse() {
	n, ok := m.selectedNode()
	if !ok {
		return
	}
	switch n.kind {
	case nodeScope, nodeProject:
		m.collapsed[n.key] = !m.collapsed[n.key]
		m.rebuild()
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

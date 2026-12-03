package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"skillmanager/internal/sanitize"
	"skillmanager/internal/skill"
)

// appName is what the header calls the program.
const appName = "skillmanager"

// View implements tea.Model.
func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "loading…"
	}
	if m.help {
		return m.finish(m.helpView())
	}

	header := m.headerView()
	footer := m.footerView()

	bodyH := m.height - 3 // header, rule, footer
	if bodyH < 5 {
		bodyH = 5
	}

	leftW := 38
	switch {
	case m.width < 64:
		leftW = 24
	case m.width < 90:
		leftW = 30
	case m.width < 120:
		leftW = 34
	}
	if leftW > m.width/2 {
		leftW = m.width / 2
	}
	rightW := m.width - leftW

	skillsH := bodyH * 45 / 100
	if skillsH < 4 {
		skillsH = 4
	}
	previewH := bodyH - skillsH
	if previewH < 4 {
		previewH = 4
		skillsH = bodyH - previewH
	}

	left := m.pane("Sources", "", m.treeBody(leftW-2, bodyH-2), leftW, bodyH, m.focus == focusTree)
	skills := m.pane("Skills", m.skillsSubtitle(), m.skillsBody(rightW-2, skillsH-2), rightW, skillsH, m.focus == focusSkills)
	preview := m.pane("Preview", m.previewSubtitle(), m.previewBody(rightW-2, previewH-2), rightW, previewH, false)

	right := lipgloss.JoinVertical(lipgloss.Left, skills, preview)
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, right)

	return m.finish(lipgloss.JoinVertical(lipgloss.Left, header, m.ruleLine(), body, footer))
}

// finish clips the frame to the terminal, pads it to the full screen and paints
// the black canvas. Both the main view and the help screen go through it.
func (m *Model) finish(frame string) string {
	lines := strings.Split(frame, "\n")
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	for i, line := range lines {
		switch w := lipgloss.Width(line); {
		case w > m.width:
			lines[i] = truncStyled(line, m.width)
		case w < m.width:
			// Pad to the full width so the canvas covers the row.
			lines[i] = line + space(m.width-w)
		}
	}
	// Fill the screen: a short frame would leave the terminal's own background
	// showing below the footer.
	for len(lines) < m.height {
		lines = append(lines, space(m.width))
	}
	for i, line := range lines {
		lines[i] = paintBlack(line)
	}
	return strings.Join(lines, "\n")
}

// blackBG paints rows with an explicit black background. The terminal's own
// default background (and colour scheme) is overridden while the program runs,
// so the palette is the same everywhere instead of inheriting the user's theme.
const blackBG = "\x1b[48;5;16m"

// paintBlack re-asserts the background after every SGR reset, because a nested
// style (a pill, a selected row, glamour's markdown) ends with one and would
// otherwise drop back to the terminal default mid-line.
func paintBlack(line string) string {
	return blackBG + strings.ReplaceAll(line, "\x1b[0m", "\x1b[0m"+blackBG)
}

// truncStyled is a last-resort clip for a styled line; every row is built to
// the right width, so it should never fire.
func truncStyled(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(w).Render(s)
}

// scanLabel is the timing in the header: a live walk's duration, or how old the
// cached scan is so it is obvious that `r` has something to refresh.
func (m *Model) scanLabel() string {
	c := m.app.Cat
	if c.Cached {
		return m.ic.Get("refresh") + " cached " + shortAge(c.ScannedAt)
	}
	return m.ic.Get("clock") + fmt.Sprintf(" %dms", c.DurationMS)
}

func shortAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
}

func (m *Model) ruleLine() string {
	return ruleStyle.Render(strings.Repeat("─", m.width))
}

// headerView is the brand line: name, on/off pills, catalog facts, icon mode.
func (m *Model) headerView() string {
	c := m.app.Cat
	brand := brandStyle.Render(m.ic.Get("brand")+" "+appName) + "  "
	on := pillOnStyle.Render(m.ic.Status(true) + fmt.Sprintf(" %d on", c.Stats.Enabled))
	off := pillOffStyle.Render(m.ic.Status(false) + fmt.Sprintf(" %d off", c.Stats.Disabled))
	pills := on + " " + off
	facts := mutedStyle.Render(fmt.Sprintf("%d skills · %s · %s",
		len(c.Skills()), plural(len(c.Sources), "source"), plural(len(c.Projects), "project")))
	elapsed := mutedStyle.Render(m.scanLabel())
	right := mutedStyle.Render(fmt.Sprintf("%s icons", m.ic.Mode()))

	w := lipgloss.Width

	// Full line: brand, pills, facts, timing, icon mode.
	// Two three-space separators sit between pills, facts and elapsed.
	if w(brand)+w(pills)+w(facts)+w(elapsed)+w(right)+6 <= m.width {
		gap := m.width - w(brand) - w(pills) - w(facts) - w(elapsed) - w(right) - 6
		return brand + pills + "   " + facts + "   " + elapsed + space(gap) + right
	}
	// Drop the icon mode and timing, keep the facts.
	if w(brand)+w(pills)+w(facts)+6 <= m.width {
		return brand + pills + "   " + facts
	}
	// Narrow: pills with counts only.
	if w(brand)+w(pills)+2 <= m.width {
		return brand + pills
	}
	if w(brand) <= m.width {
		return brand
	}
	return brandStyle.Render(m.ic.Get("brand") + " " + truncShort(appName, max(4, m.width)))
}

// paneHeader renders the first line inside a pane: a focus bar, the title, an
// optional muted suffix, and a pad to the inner width.
func paneHeader(title, suffix string, w int, active bool) string {
	mark, ts := "  ", paneTitleIdleStyle
	if active {
		mark, ts = "▌ ", paneTitleStyle
	}
	used := lipgloss.Width(mark) + lipgloss.Width(title)
	line := ts.Render(mark + title)
	if suffix != "" && used+4 <= w {
		s := truncShort(suffix, w-used-2)
		line += "  " + mutedStyle.Render(s)
		used += 2 + lipgloss.Width(s)
	}
	return line + space(w-used)
}

func (m *Model) pane(title, suffix, body string, w, h int, active bool) string {
	if w < 8 || h < 3 {
		return ""
	}
	innerW, innerH := w-2, h-2
	lines := []string{paneHeader(title, suffix, innerW, active)}
	lines = append(lines, strings.Split(body, "\n")...)
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	for len(lines) < innerH {
		lines = append(lines, "")
	}
	st := paneStyle
	if active {
		st = paneActiveStyle
	}
	return st.Width(innerW).Height(innerH).Render(strings.Join(lines, "\n"))
}

// rowLine lays styled segments out left to right, pushes an optional styled
// right-hand label to the edge, and paints the selection background across the
// whole width.
func rowLine(segs []string, right string, w int, selected bool) string {
	rightW := lipgloss.Width(right)
	bodyW := w
	if right != "" {
		bodyW = w - rightW - 1
	}
	if bodyW < 4 {
		bodyW, right = w, ""
	}

	var b strings.Builder
	used := 0
	for _, s := range segs {
		sw := lipgloss.Width(s)
		if used+sw > bodyW {
			break
		}
		b.WriteString(s)
		used += sw
	}
	if right == "" {
		b.WriteString(space(w - used))
	} else {
		b.WriteString(space(bodyW-used) + " " + right)
	}

	line := b.String()
	if selected {
		return selectedStyle.Render(line)
	}
	return line
}

func (m *Model) treeBody(w, h int) string {
	if len(m.tree) == 0 {
		return mutedStyle.Render(m.ic.Get("warn") + " no skill directories found")
	}
	start := clamp(m.cursor-h/2, 0, max(0, len(m.tree)-h))
	end := min(len(m.tree), start+h)

	var lines []string
	for i := start; i < end; i++ {
		n := m.tree[i]
		selected := i == m.cursor

		var segs []string
		if selected {
			segs = append(segs, accentBar.Render("▌"))
		} else {
			segs = append(segs, " ")
		}

		switch n.kind {
		case nodeScope, nodeProject:
			chev := m.ic.Get("chevron-down")
			if m.collapsed[n.key] {
				chev = m.ic.Get("chevron-right")
			}
			segs = append(segs,
				mutedStyle.Render(chev)+" ",
				accentBar.Render(n.icon)+" ",
				strongStyle.Render(n.label),
			)
			if n.detail != "" {
				segs = append(segs, "  "+mutedStyle.Render(n.detail))
			}
		case nodeSource:
			segs = append(segs,
				"  ",
				mutedStyle.Render("└ "),
				mutedStyle.Render(n.icon)+" ",
				textStyle.Render(n.label),
			)
			if n.detail != "" {
				segs = append(segs, "  "+mutedStyle.Render(n.detail))
			}
		}

		right := ""
		if n.count > 0 {
			right = badgeStyle.Render(fmt.Sprintf(" %d ", n.count))
		}
		lines = append(lines, rowLine(segs, right, w, selected))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) skillsSubtitle() string {
	sub := ""
	if n, ok := m.selectedNode(); ok {
		sub = n.label
	}
	if f := m.filter.Value(); f != "" {
		if sub != "" {
			sub += " · "
		}
		sub += m.ic.Get("filter") + " " + sanitize.Line(f)
		if m.filtering {
			sub += "▏"
		}
	}
	return sub
}

func (m *Model) previewSubtitle() string {
	sk, ok := m.selectedSkill()
	if !ok {
		return ""
	}
	return sanitize.Line(sk.Name)
}

func (m *Model) skillsBody(w, h int) string {
	if len(m.skills) == 0 {
		if m.filter.Value() != "" {
			return mutedStyle.Render(m.ic.Get("filter") + " nothing matches this filter")
		}
		return mutedStyle.Render("nothing here — pick another node in the tree")
	}

	nameW := 0
	for _, sk := range m.skills {
		if n := len([]rune(sk.Name)); n > nameW {
			nameW = n
		}
	}
	if nameW > 24 {
		nameW = 24
	}

	start := clamp(m.skillAt-h/2, 0, max(0, len(m.skills)-h))
	end := min(len(m.skills), start+h)

	var lines []string
	for i := start; i < end; i++ {
		lines = append(lines, m.skillLine(m.skills[i], i == m.skillAt, nameW, w))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) skillLine(sk skill.Skill, selected bool, nameW, w int) string {
	stateStyle := okStyle
	if !sk.Enabled {
		stateStyle = offStyle
	}
	var segs []string
	if selected {
		segs = append(segs, accentBar.Render("▌"))
	} else {
		segs = append(segs, " ")
	}
	segs = append(segs,
		stateStyle.Render(" "+m.ic.Status(sk.Enabled))+" ",
		textStyle.Render(fit(sanitize.Line(sk.Name), nameW))+"  ",
	)

	desc := sanitize.Line(sk.Description)
	if !sk.Enabled {
		desc = "disabled — " + desc
	}
	if desc != "" {
		segs = append(segs, mutedStyle.Render(desc))
	}

	badges := []string{}
	if s, ok := m.app.Cat.SourceByKey(sk.SourceKey); ok && s.ReadOnly {
		badges = append(badges, m.ic.Get("lock"))
	}
	if sk.Project != "" {
		badges = append(badges, m.ic.Get("project"))
	}
	right := ""
	if len(badges) > 0 {
		right = mutedStyle.Render(strings.Join(badges, " "))
	}
	return rowLine(segs, right, w, selected)
}

func (m *Model) previewBody(w, h int) string {
	if m.preview == "" {
		return mutedStyle.Render("select a skill to preview its SKILL.md")
	}
	rendered := renderMarkdown(m.preview, w)
	lines := strings.Split(strings.TrimRight(rendered, "\n"), "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	return strings.Join(lines, "\n")
}

// renderMarkdown falls back to the raw text when glamour cannot render it.
// The wrap width leaves room for glamour's own document margin, otherwise its
// lines are a little wider than the pane and the terminal wraps them, which
// pushes content past the box border.
func renderMarkdown(md string, width int) string {
	inner := width - 4
	if inner < 16 {
		inner = 16
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(inner),
	)
	if err != nil {
		return md
	}
	out, err := r.Render(md)
	if err != nil {
		return md
	}
	// Trim glamour's left margin so the text lines up with the pane.
	var kept []string
	for _, line := range strings.Split(out, "\n") {
		kept = append(kept, strings.TrimPrefix(line, "  "))
	}
	return strings.Join(kept, "\n")
}

type hint struct{ key, label string }

// footerView puts a keycap cheat-sheet on the left and the status pill on the
// right, dropping hints that do not fit before it drops the status.
func (m *Model) footerView() string {
	status := m.statusPill()
	budget := m.width - lipgloss.Width(status) - 1
	if status == "" || budget < 12 {
		budget = m.width
		status = ""
	}
	return m.hintsView(budget) + space(max(0, m.width-budget-lipgloss.Width(status))) + status
}

func (m *Model) hintsView(budget int) string {
	hints := []hint{
		{"space", "toggle"},
		{"a", "all off"},
		{"u", "undo"},
		{"/", "filter"},
		{"e", "edit"},
		{"r", "rescan"},
		{"?", "help"},
		{"q/esc", "quit"},
	}
	var b strings.Builder
	used := 0
	for _, h := range hints {
		piece := keycapStyle.Render(h.key) + " " + mutedStyle.Render(h.label) + "  "
		pw := lipgloss.Width(piece)
		if used+pw > budget {
			break
		}
		b.WriteString(piece)
		used += pw
	}
	if used < budget {
		b.WriteString(space(budget - used))
	}
	return b.String()
}

func (m *Model) statusPill() string {
	if m.status == "" {
		return ""
	}
	text := truncShort(m.status, max(12, m.width/2))
	if m.statusOK {
		return statusOK.Render(m.ic.Status(true) + " " + text + " ")
	}
	return statusErr.Render(m.ic.Get("warn") + " " + text + " ")
}

func (m *Model) helpView() string {
	type row struct{ keys, what string }
	groups := []struct {
		title string
		rows  []row
	}{
		{"move", []row{
			{"j / k, ↓ / ↑", "down / up"},
			{"h / l, ← / →", "collapse, expand, switch pane"},
			{"tab", "sources ⇄ skills"},
			{"g / G", "first / last"},
		}},
		{"skill", []row{
			{"space, x", "toggle the selected skill"},
			{"a", "switch off everything in view"},
			{"u", "undo the last toggle"},
			{"/", "filter by name or description"},
			{"e", "edit SKILL.md in $EDITOR"},
			{"o", "open the skill folder"},
		}},
		{"app", []row{
			{"r", "rescan everything (replaces the scan cache)"},
			{"?", "close this help"},
			{"q, esc, ctrl+c", "quit"},
		}},
	}

	var b strings.Builder
	b.WriteString(brandStyle.Render(m.ic.Get("brand")+" "+appName) + "  " + mutedStyle.Render("keys") + "\n\n")
	for _, g := range groups {
		b.WriteString(accentBar.Render(g.title) + "\n")
		for _, r := range g.rows {
			b.WriteString("  " + textStyle.Render(fit(r.keys, 16)) + mutedStyle.Render(r.what) + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(mutedStyle.Render(fmt.Sprintf("  %d skills · %s · %s",
		len(m.app.Cat.Skills()), plural(len(m.app.Cat.Sources), "source"), plural(len(m.app.Cat.Projects), "project"))) + "\n")
	b.WriteString(mutedStyle.Render("  Disabling moves a skill folder into the quarantine; nothing is deleted.\n  Restart the agent session for most tools to pick it up.") + "\n")
	b.WriteString(mutedStyle.Render(fmt.Sprintf("  Scans are cached for %s; r rescans now.", m.app.Cfg.CacheTTL)) + "\n")

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colAccent).
		Padding(1, 2)
	if m.width > 0 && m.width < 70 {
		box = box.MaxWidth(max(20, m.width-2))
	}
	return box.Render(b.String())
}

// plural renders "1 source" / "3 sources".
func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

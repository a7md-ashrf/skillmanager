// Package catalog aggregates discovered sources and skills into the single
// snapshot the CLI, the TUI and --json output all render from.
package catalog

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
	"skillmanager/internal/xdg"
)

// Source is one physical directory agents read skills from. Sources are the
// unit of management: disabling a directory affects every agent that reads it.
type Source struct {
	Key          string        `json:"key"`
	Provider     string        `json:"provider"`
	ProviderName string        `json:"provider_name"`
	Scope        skill.Scope   `json:"scope"`
	Path         string        `json:"path"`
	Display      string        `json:"display"`
	Agents       []string      `json:"agents"`
	Project      string        `json:"project,omitempty"`
	Icon         string        `json:"icon,omitempty"`
	Skills       []skill.Skill `json:"skills"`
	ReadOnly     bool          `json:"read_only"`
	Unclaimed    bool          `json:"unclaimed"`
	Err          string        `json:"error,omitempty"`
}

// Project is a detected project root, with an icon key describing its stack.
type Project struct {
	Root      string   `json:"root"`
	Name      string   `json:"name"`
	Display   string   `json:"display"`
	Language  string   `json:"language,omitempty"`
	Framework string   `json:"framework,omitempty"`
	Icon      string   `json:"icon"`
	Badges    []string `json:"badges,omitempty"`
	Sources   []string `json:"sources,omitempty"` // source keys
}

// Stats summarises a scan.
type Stats struct {
	Sources  int      `json:"sources"`
	Projects int      `json:"projects"`
	Skills   int      `json:"skills"`
	Enabled  int      `json:"enabled"`
	Disabled int      `json:"disabled"`
	Agents   []string `json:"agents"`
}

// Catalog is a complete snapshot of the machine's skills.
type Catalog struct {
	Home       string    `json:"home"`
	ScannedAt  time.Time `json:"scanned_at"`
	DurationMS int64     `json:"scan_duration_ms"`
	// Cached marks a snapshot that came from the scan cache instead of a live
	// walk, so the UI can say how old it is and offer a rescan.
	Cached   bool            `json:"cached,omitempty"`
	Sources  []Source        `json:"sources"`
	Projects []Project       `json:"projects"`
	Disabled []journal.Entry `json:"disabled"`
	Warnings []string        `json:"warnings,omitempty"`
	Stats    Stats           `json:"stats"`
}

// Skills returns every skill in the catalog, sources in display order.
func (c Catalog) Skills() []skill.Skill {
	out := make([]skill.Skill, 0, c.Stats.Skills)
	for _, s := range c.Sources {
		out = append(out, s.Skills...)
	}
	return out
}

// SourceByKey finds a source by its key.
func (c Catalog) SourceByKey(key string) (Source, bool) {
	for _, s := range c.Sources {
		if s.Key == key {
			return s, true
		}
	}
	return Source{}, false
}

// Agents returns the sorted set of agents any source is shared with.
func (c Catalog) Agents() []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range c.Sources {
		for _, a := range s.Agents {
			if !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Finalize attaches quarantined skills to their sources, sorts everything and
// computes stats. It is the last step of every scan.
func (c *Catalog) Finalize(entries []journal.Entry) {
	c.Disabled = entries
	for _, e := range entries {
		key := e.SourceKey
		idx := -1
		for i, s := range c.Sources {
			if s.Key == key {
				idx = i
				break
			}
		}
		if idx < 0 {
			// The whole source directory is gone; keep the entry visible so it
			// can still be restored.
			path := filepath.Dir(filepath.Dir(e.OriginPath))
			c.Sources = append(c.Sources, Source{
				Key:          key,
				Provider:     e.Provider,
				ProviderName: e.Provider,
				Scope:        e.Scope,
				Path:         path,
				Display:      xdg.Collapse(c.Home, path),
				Project:      e.Project,
				Icon:         "skill",
			})
			idx = len(c.Sources) - 1
		}

		// Finalize runs again on every toggle, sometimes with the very entry it
		// already attached. Patch the existing row instead of appending a second
		// one, or the list and the counts grow on each toggle.
		src := &c.Sources[idx]
		if i := indexOfItem(src.Skills, e.OriginPath); i >= 0 {
			sk := &src.Skills[i]
			sk.Enabled = false
			sk.Disabled = &skill.Disabled{EntryID: e.ID, StorePath: e.StorePath, DisabledAt: e.DisabledAt}
			sk.Files, sk.Bytes = e.Files, e.Bytes
			continue
		}
		src.Skills = append(src.Skills, SkillFromEntry(e))
	}
	for i := range c.Sources {
		sort.SliceStable(c.Sources[i].Skills, func(a, b int) bool {
			return strings.ToLower(c.Sources[i].Skills[a].Name) < strings.ToLower(c.Sources[i].Skills[b].Name)
		})
	}
	sort.SliceStable(c.Sources, func(i, j int) bool {
		a, b := c.Sources[i], c.Sources[j]
		if a.Scope != b.Scope {
			return scopeRank(a.Scope) < scopeRank(b.Scope)
		}
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		if a.ProviderName != b.ProviderName {
			return strings.ToLower(a.ProviderName) < strings.ToLower(b.ProviderName)
		}
		return a.Path < b.Path
	})
	sort.SliceStable(c.Projects, func(i, j int) bool { return c.Projects[i].Name < c.Projects[j].Name })
	c.recount()
}

// indexOfItem finds the skill row backed by a filesystem item, which is how a
// journal entry and a scanned skill are matched.
func indexOfItem(skills []skill.Skill, item string) int {
	item = filepath.Clean(item)
	for i, sk := range skills {
		if filepath.Clean(sk.ItemPath()) == item || filepath.Clean(sk.Entry) == item {
			return i
		}
	}
	return -1
}

// recount recomputes the statistics from the current sources.
func (c *Catalog) recount() {
	c.Stats = Stats{Sources: len(c.Sources), Projects: len(c.Projects)}
	for _, s := range c.Sources {
		for _, sk := range s.Skills {
			c.Stats.Skills++
			if sk.Enabled {
				c.Stats.Enabled++
			} else {
				c.Stats.Disabled++
			}
		}
	}
	c.Stats.Agents = c.Agents()
}

// SkillFromEntry rebuilds the disabled skill row for a journal entry.
func SkillFromEntry(e journal.Entry) skill.Skill {
	isFile := e.Kind == "file"
	dir := e.OriginPath
	if !isFile {
		dir = e.OriginPath
	}
	return skill.Skill{
		Name:      e.SkillName,
		Dir:       dir,
		Entry:     filepath.Join(e.OriginPath, "SKILL.md"),
		SourceKey: e.SourceKey,
		Provider:  e.Provider,
		Scope:     e.Scope,
		Project:   e.Project,
		Enabled:   false,
		IsFile:    isFile,
		Files:     e.Files,
		Bytes:     e.Bytes,
		Disabled: &skill.Disabled{
			EntryID:    e.ID,
			StorePath:  e.StorePath,
			DisabledAt: e.DisabledAt,
		},
	}
}

func scopeRank(s skill.Scope) int {
	switch s {
	case skill.ScopeUser:
		return 0
	case skill.ScopeProject:
		return 1
	case skill.ScopeAdmin:
		return 2
	}
	return 3
}

// Filter narrows sources and skills in place, returning a new catalog.
func (c Catalog) Filter(scope skill.Scope, provider, agent string, onlyDisabled bool) Catalog {
	out := c
	out.Sources = nil
	out.Projects = nil
	for _, s := range c.Sources {
		if scope != "" && s.Scope != scope {
			continue
		}
		if provider != "" && s.Provider != provider {
			continue
		}
		if agent != "" && !containsFold(s.Agents, agent) {
			continue
		}
		var kept []skill.Skill
		for _, sk := range s.Skills {
			if onlyDisabled && sk.Enabled {
				continue
			}
			kept = append(kept, sk)
		}
		if len(kept) == 0 {
			continue
		}
		s.Skills = kept
		out.Sources = append(out.Sources, s)
	}
	keys := map[string]bool{}
	for _, s := range out.Sources {
		if s.Project != "" {
			keys[s.Project] = true
		}
	}
	for _, p := range c.Projects {
		if keys[p.Root] {
			out.Projects = append(out.Projects, p)
		}
	}
	// Recount, or `list --off` would report the unfiltered totals.
	out.recount()
	return out
}

func containsFold(list []string, want string) bool {
	for _, v := range list {
		if strings.EqualFold(v, want) {
			return true
		}
	}
	return false
}

package discover

import (
	_ "embed"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"skillmanager/internal/xdg"
)

// embeddedProviders ships the documented skill locations of every supported
// agent, so a fresh install already finds them.
//
//go:embed providers.toml
var embeddedProviders string

// Provider describes one agent's skill directories, as documented by that
// agent. It is data so a new agent is a config entry, not a code change.
type Provider struct {
	ID           string   `toml:"id"`
	Name         string   `toml:"name"`
	Icon         string   `toml:"icon"`
	Homepage     string   `toml:"homepage"`
	UserPaths    []string `toml:"user_paths"`
	ProjectPaths []string `toml:"project_paths"`
	AdminPaths   []string `toml:"admin_paths"`
	// ManagedPaths are agent-managed subtrees that must never surface as
	// user-managed sources, even though they contain SKILL.md files.
	ManagedPaths []string `toml:"managed_paths"`
	Compat       []string `toml:"compat"`
}

type providerFile struct {
	Version  int        `toml:"version"`
	Provider []Provider `toml:"provider"`
}

// ProviderSet is the loaded provider list with pre-computed path attribution.
type ProviderSet struct {
	list          []Provider
	byID          map[string]Provider
	userAgents    map[string][]string
	projectAgents map[string][]string
	adminAgents   map[string][]string
	managed       []string
}

// LoadProviders parses the embedded provider list, then merges an optional
// user file (same id replaces, new ids are appended).
func LoadProviders(userFile string) (*ProviderSet, []string, error) {
	var warnings []string
	base, err := parseProviders(embeddedProviders)
	if err != nil {
		return nil, nil, err
	}
	if userFile != "" {
		if data, err := os.ReadFile(userFile); err == nil {
			user, err := parseProviders(string(data))
			if err != nil {
				warnings = append(warnings, "ignoring "+userFile+": "+err.Error())
			} else {
				base = mergeProviders(base, user)
			}
		}
	}
	return NewProviderSet(base, warnings...), warnings, nil
}

func parseProviders(text string) ([]Provider, error) {
	var pf providerFile
	if err := toml.Unmarshal([]byte(text), &pf); err != nil {
		return nil, err
	}
	return pf.Provider, nil
}

func mergeProviders(base, override []Provider) []Provider {
	out := append([]Provider(nil), base...)
	for _, p := range override {
		replaced := false
		for i := range out {
			if out[i].ID == p.ID {
				if p.Name == "" {
					p.Name = out[i].Name
				}
				out[i] = p
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, p)
		}
	}
	return out
}

// NewProviderSet indexes providers and works out, per directory, which agents
// read it (a provider's own paths plus the paths of providers it is
// compatible with).
func NewProviderSet(list []Provider, warnings ...string) *ProviderSet {
	ps := &ProviderSet{
		list:          append([]Provider(nil), list...),
		byID:          map[string]Provider{},
		userAgents:    map[string][]string{},
		projectAgents: map[string][]string{},
		adminAgents:   map[string][]string{},
	}
	sort.SliceStable(ps.list, func(i, j int) bool { return ps.list[i].ID < ps.list[j].ID })
	for _, p := range ps.list {
		ps.byID[p.ID] = p
	}
	for _, p := range ps.list {
		effective := ps.effective(p)
		for _, path := range effective.UserPaths {
			ps.userAgents[cleanAbs(path)] = addAgent(ps.userAgents[cleanAbs(path)], p.ID)
		}
		for _, path := range effective.ProjectPaths {
			key := cleanRel(path)
			ps.projectAgents[key] = addAgent(ps.projectAgents[key], p.ID)
		}
		for _, path := range effective.AdminPaths {
			ps.adminAgents[cleanAbs(path)] = addAgent(ps.adminAgents[cleanAbs(path)], p.ID)
		}
		for _, path := range p.ManagedPaths {
			if c := cleanAbs(path); c != "" {
				ps.managed = append(ps.managed, c)
			}
		}
	}
	return ps
}

func (ps *ProviderSet) effective(p Provider) Provider {
	out := p
	for _, id := range p.Compat {
		other, ok := ps.byID[id]
		if !ok {
			continue
		}
		out.UserPaths = appendUnique(out.UserPaths, other.UserPaths...)
		out.ProjectPaths = appendUnique(out.ProjectPaths, other.ProjectPaths...)
		out.AdminPaths = appendUnique(out.AdminPaths, other.AdminPaths...)
		out.ManagedPaths = appendUnique(out.ManagedPaths, other.ManagedPaths...)
	}
	return out
}

// List returns providers sorted by id.
func (ps *ProviderSet) List() []Provider { return ps.list }

// Find looks a provider up by id.
func (ps *ProviderSet) Find(id string) (Provider, bool) {
	p, ok := ps.byID[id]
	return p, ok
}

// UserPathAgents reports which agents read an absolute user-scope directory.
func (ps *ProviderSet) UserPathAgents(path string) []string {
	return append([]string(nil), ps.userAgents[cleanAbs(path)]...)
}

// ProjectPathAgents reports which agents read a project-relative directory.
func (ps *ProviderSet) ProjectPathAgents(rel string) []string {
	return append([]string(nil), ps.projectAgents[cleanRel(rel)]...)
}

// IsManagedPath reports whether path is an agent-managed subtree (or inside
// one) that must not surface as a user-managed source.
func (ps *ProviderSet) IsManagedPath(path string) bool {
	path = cleanAbs(path)
	for _, m := range ps.managed {
		if path == m || strings.HasPrefix(path, m+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// AdminPathAgents reports which agents read an absolute admin directory.
func (ps *ProviderSet) AdminPathAgents(path string) []string {
	return append([]string(nil), ps.adminAgents[cleanAbs(path)]...)
}

// OwnUserPath reports whether a provider claims a path itself (not via compat),
// used to attribute extra sources.
func (ps *ProviderSet) OwnUserPath(id string) []string {
	p, ok := ps.byID[id]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(p.UserPaths))
	for _, v := range p.UserPaths {
		out = append(out, cleanAbs(v))
	}
	return out
}

func cleanAbs(p string) string { return filepath.Clean(xdg.Expand(p)) }

func cleanRel(p string) string {
	return filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(p))))
}

func addAgent(list []string, id string) []string {
	for _, v := range list {
		if v == id {
			return list
		}
	}
	list = append(list, id)
	sort.Strings(list)
	return list
}

func appendUnique(dst []string, extra ...string) []string {
	for _, e := range extra {
		found := false
		for _, d := range dst {
			if d == e {
				found = true
				break
			}
		}
		if !found {
			dst = append(dst, e)
		}
	}
	return dst
}

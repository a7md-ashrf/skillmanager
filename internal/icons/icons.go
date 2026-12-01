// Package icons holds every glyph skillmanager can print, in one table, with an
// ASCII fallback so the tool stays readable without a Nerd Font.
package icons

import (
	"os"
	"sort"
	"strings"
)

// Mode selects which glyph set is used.
type Mode string

const (
	ModeAuto  Mode = "auto"
	ModeNerd  Mode = "nerd"
	ModeASCII Mode = "ascii"
	ModeNone  Mode = "none"
)

// Definition is one glyph, with its Nerd Font and ASCII forms.
type Definition struct {
	Key   string
	Name  string
	Nerd  string
	ASCII string
}

// definitions is deliberately the single place glyphs live.
var definitions = []Definition{
	{Key: "go", Name: "Go", Nerd: "\ue627", ASCII: "go"},
	{Key: "rust", Name: "Rust", Nerd: "\ue7a8", ASCII: "rs"},
	{Key: "python", Name: "Python", Nerd: "\ue73c", ASCII: "py"},
	{Key: "javascript", Name: "JavaScript", Nerd: "\ue781", ASCII: "js"},
	{Key: "typescript", Name: "TypeScript", Nerd: "\ue628", ASCII: "ts"},
	{Key: "node", Name: "Node.js", Nerd: "\ue718", ASCII: "no"},
	{Key: "react", Name: "React", Nerd: "\ue7ba", ASCII: "re"},
	{Key: "next", Name: "Next.js", Nerd: "\u25b2", ASCII: "nx"},
	{Key: "nuxt", Name: "Nuxt", Nerd: "\u25b3", ASCII: "nu"},
	{Key: "vue", Name: "Vue", Nerd: "\ue6a0", ASCII: "vu"},
	{Key: "svelte", Name: "Svelte", Nerd: "\ue697", ASCII: "sv"},
	{Key: "angular", Name: "Angular", Nerd: "\ue753", ASCII: "ng"},
	{Key: "astro", Name: "Astro", Nerd: "\u2726", ASCII: "as"},
	{Key: "solid", Name: "Solid", Nerd: "\u25c6", ASCII: "so"},
	{Key: "remix", Name: "Remix", Nerd: "\u25c8", ASCII: "rx"},
	{Key: "electron", Name: "Electron", Nerd: "\u25c9", ASCII: "el"},
	{Key: "java", Name: "Java", Nerd: "\ue738", ASCII: "jv"},
	{Key: "kotlin", Name: "Kotlin", Nerd: "\ue634", ASCII: "kt"},
	{Key: "swift", Name: "Swift", Nerd: "\ue755", ASCII: "sw"},
	{Key: "ruby", Name: "Ruby", Nerd: "\ue739", ASCII: "rb"},
	{Key: "php", Name: "PHP", Nerd: "\ue73d", ASCII: "php"},
	{Key: "c", Name: "C", Nerd: "\ue61e", ASCII: "c"},
	{Key: "cpp", Name: "C++", Nerd: "\ue61d", ASCII: "c++"},
	{Key: "csharp", Name: "C#", Nerd: "\ue7b2", ASCII: "c#"},
	{Key: "dart", Name: "Dart", Nerd: "\ue798", ASCII: "dt"},
	{Key: "flutter", Name: "Flutter", Nerd: "\ue7a7", ASCII: "fl"},
	{Key: "elixir", Name: "Elixir", Nerd: "\ue62d", ASCII: "ex"},
	{Key: "lua", Name: "Lua", Nerd: "\ue620", ASCII: "lua"},
	{Key: "haskell", Name: "Haskell", Nerd: "\ue777", ASCII: "hs"},
	{Key: "zig", Name: "Zig", Nerd: "\ue6a9", ASCII: "zig"},
	{Key: "docker", Name: "Docker", Nerd: "\ue7b0", ASCII: "dk"},
	{Key: "brand", Name: "Application", Nerd: "\uf0d0", ASCII: "*"},
	{Key: "chevron-down", Name: "Expanded", Nerd: "\uf078", ASCII: "v"},
	{Key: "chevron-right", Name: "Collapsed", Nerd: "\uf054", ASCII: ">"},
	{Key: "file", Name: "File", Nerd: "\uf15b", ASCII: "#"},
	{Key: "filter", Name: "Filter", Nerd: "\uf002", ASCII: "/"},
	{Key: "refresh", Name: "Rescan", Nerd: "\uf021", ASCII: "r"},
	{Key: "help", Name: "Help", Nerd: "\uf059", ASCII: "?"},
	{Key: "edit", Name: "Edit", Nerd: "\uf040", ASCII: "e"},
	{Key: "clock", Name: "Elapsed", Nerd: "\uf017", ASCII: "t"},
	{Key: "project", Name: "Project", Nerd: "\uf07b", ASCII: "[]"},
	{Key: "folder", Name: "Folder", Nerd: "\uf07b", ASCII: "[]"},
	{Key: "folder-open", Name: "Folder (open)", Nerd: "\uf07c", ASCII: "[-]"},
	{Key: "skill", Name: "Skill", Nerd: "\uf02d", ASCII: "*"},
	{Key: "on", Name: "Enabled", Nerd: "\uf00c", ASCII: "[on]"},
	{Key: "off", Name: "Disabled", Nerd: "\uf00d", ASCII: "[off]"},
	{Key: "lock", Name: "Read-only", Nerd: "\uf023", ASCII: "ro"},
	{Key: "warn", Name: "Warning", Nerd: "\uf071", ASCII: "!"},
	{Key: "user", Name: "User scope", Nerd: "\uf007", ASCII: "usr"},
	{Key: "admin", Name: "Admin scope", Nerd: "\uf0e7", ASCII: "adm"},
	{Key: "unclaimed", Name: "Unclaimed", Nerd: "\uf128", ASCII: "?"},
	{Key: "agent", Name: "Agent", Nerd: "\uf0c0", ASCII: "ag"},
	{Key: "claude", Name: "Claude Code", Nerd: "\u273b", ASCII: "cc"},
	{Key: "agents", Name: "Shared agents dir", Nerd: "\u25c7", ASCII: "ag"},
	{Key: "opencode", Name: "OpenCode", Nerd: "\u25a3", ASCII: "oc"},
	{Key: "openai", Name: "Codex", Nerd: "\u25a0", ASCII: "cx"},
	{Key: "cursor", Name: "Cursor", Nerd: "\u25b6", ASCII: "cu"},
	{Key: "copilot", Name: "Copilot", Nerd: "\u25cf", ASCII: "gh"},
	{Key: "gemini", Name: "Gemini CLI", Nerd: "\u2727", ASCII: "gm"},
	{Key: "windsurf", Name: "Windsurf", Nerd: "\u2248", ASCII: "ws"},
	{Key: "roo", Name: "Roo Code", Nerd: "\u25d0", ASCII: "roo"},
	{Key: "pi", Name: "pi", Nerd: "\u03c0", ASCII: "pi"},
}

var byKey = func() map[string]Definition {
	m := make(map[string]Definition, len(definitions))
	for _, d := range definitions {
		m[d.Key] = d
	}
	return m
}()

// Set renders glyphs in one mode.
type Set struct {
	mode Mode
}

// New returns a glyph set for a config value: auto, nerd, ascii or none.
func New(spec string) Set {
	switch Mode(strings.ToLower(strings.TrimSpace(spec))) {
	case ModeASCII:
		return Set{mode: ModeASCII}
	case ModeNone:
		return Set{mode: ModeNone}
	case ModeNerd:
		return Set{mode: ModeNerd}
	default:
		return Set{mode: ModeAuto}
	}
}

// Mode reports the resolved mode.
func (s Set) Mode() Mode {
	if s.mode == ModeAuto {
		// Default to Nerd Font glyphs (the point of the tool); the ASCII
		// fallback is one config value or --icons ascii away.
		if v := strings.ToLower(os.Getenv("SKILLMANAGER_ICONS")); v != "" {
			return New(v).Mode()
		}
		return ModeNerd
	}
	return s.mode
}

// Get returns the glyph for a key, falling back to a generic marker.
func (s Set) Get(key string) string {
	if s.Mode() == ModeNone {
		return ""
	}
	d, ok := byKey[key]
	if !ok {
		d = byKey["skill"]
	}
	if s.Mode() == ModeASCII {
		return d.ASCII
	}
	return d.Nerd
}

// Status returns the on/off glyph for a skill.
func (s Set) Status(enabled bool) string {
	if enabled {
		return s.Get("on")
	}
	return s.Get("off")
}

// Definitions exposes the whole table for `skillmanager glyphs`.
func Definitions() []Definition {
	out := append([]Definition(nil), definitions...)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

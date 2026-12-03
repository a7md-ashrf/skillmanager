// Package config loads skillmanager's user configuration with sane defaults.
package config

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"skillmanager/internal/xdg"
)

// DefaultCacheTTL is how long a scan is reused when the config does not say.
const DefaultCacheTTL = 9 * time.Hour

// Config is the user-tunable behaviour of skillmanager. Every field has a default
// so an absent config file is a fully working setup.
type Config struct {
	// HomeScanDepth bounds the walk of $HOME that looks for skills no provider
	// claims. 0 disables the walk and a negative value walks the whole tree.
	HomeScanDepth int `toml:"home_scan_depth"`
	// ProjectSearchDepth is how many directory levels below a project container
	// (for example ~/projects) are searched for projects, so client/app/repo
	// is still found. 0 checks the container only, negative is unlimited.
	ProjectSearchDepth int `toml:"project_search_depth"`
	// ProjectScanDepth is how many directory levels below a project root are
	// checked for project-scoped skills (monorepos).
	ProjectScanDepth int `toml:"project_scan_depth"`
	// CacheTTL is how long a scan is reused, as a Go duration ("9h"). "0"
	// disables the cache, so every run walks the filesystem.
	CacheTTL string `toml:"cache_ttl"`
	// ProjectRoots are directories whose children are treated as projects.
	ProjectRoots []string `toml:"project_roots"`
	// Icons is one of auto, nerd, ascii, none.
	Icons string `toml:"icons"`
	// Quarantine overrides where disabled skills are stored.
	Quarantine string `toml:"quarantine"`
	// UndoDepth is how many toggles the TUI remembers for "u".
	UndoDepth int `toml:"undo_depth"`
	// Prune lists directory names never descended into.
	Prune []string `toml:"prune"`
	// ExtraSources adds skill directories that no provider claims.
	ExtraSources []ExtraSource `toml:"extra_source"`

	// Path is where the config was loaded from ("" when defaults only).
	Path string `toml:"-"`
}

// ExtraSource is an additional skill directory, attributed to a provider.
type ExtraSource struct {
	Provider string `toml:"provider"`
	Scope    string `toml:"scope"`
	Path     string `toml:"path"`
}

// Default returns the built-in configuration.
func Default() Config {
	return Config{
		// The whole home directory is searched: a skill folder nested behind
		// several layers of folders is still found. The prune list and the
		// scan cache keep that walk affordable.
		HomeScanDepth:      -1,
		ProjectSearchDepth: 3,
		ProjectScanDepth:   3,
		CacheTTL:           DefaultCacheTTL.String(),
		ProjectRoots: []string{
			"~/code", "~/dev", "~/projects", "~/Projects", "~/src", "~/work",
		},
		Icons:     "auto",
		UndoDepth: 50,
		Prune: []string{
			"node_modules", ".git", "Library", "AppData", ".cache", ".npm",
			".cargo", "target", "dist", "build", ".next", ".turbo", ".venv",
			"venv", "vendor", "Pods", ".Trash", "go", ".gradle", ".rustup",
			".local", ".bun", ".deno", ".pnpm-store", ".yarn", ".terraform",
			".m2", ".docker", ".nix-profile", "site-packages", "__pycache__",
			".idea", ".vscode", ".angular", ".svelte-kit", ".parcel-cache",
			// Tool/runtime installations: no skills live inside them, and they
			// are some of the largest trees in a home directory.
			".nvm", ".pyenv", ".conda", ".mamba", ".gem", ".nuget", ".dotnet",
			".android", ".homebrew", ".oh-my-zsh", ".sdkman",
		},
	}
}

// Load reads the config file, falling back to defaults for anything unset.
// SKILLMANAGER_CONFIG points at an alternative file (used by tests and scripts).
func Load() (Config, error) {
	cfg := Default()
	path := xdg.ConfigFile()
	if override := os.Getenv("SKILLMANAGER_CONFIG"); override != "" {
		path = xdg.Expand(override)
	}
	path = absClean(path)
	cfg.Path = path
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if _, err := toml.DecodeFile(path, &cfg); err != nil {
		return Default(), err
	}
	cfg.Path = path
	return cfg, nil
}

// CacheDuration parses CacheTTL. A missing or unparseable value falls back to
// the default, so a typo cannot silently turn the cache off.
func (c Config) CacheDuration() time.Duration {
	raw := strings.TrimSpace(c.CacheTTL)
	if raw == "" {
		return DefaultCacheTTL
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return DefaultCacheTTL
	}
	return d
}

// QuarantineRoot is where disabled skills live when the config does not say.
func (c Config) QuarantineRoot() string {
	if c.Quarantine != "" {
		return resolveConfigPath(c.Quarantine, c.Path)
	}
	return absClean(filepath.Join(xdg.StateDir(), "disabled"))
}

// resolveConfigPath expands ~ and makes p absolute. Relative paths in a config
// file are relative to that file's directory, not to the caller's cwd.
func resolveConfigPath(p, configPath string) string {
	p = xdg.Expand(strings.TrimSpace(p))
	if p == "" {
		return p
	}
	if filepath.IsAbs(p) {
		return absClean(p)
	}
	base := "."
	if configPath != "" {
		base = filepath.Dir(configPath)
	} else if cwd, err := os.Getwd(); err == nil {
		base = cwd
	}
	return absClean(filepath.Join(base, p))
}

func absClean(p string) string {
	if p == "" {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

// JournalPath is the file recording every disabled skill.
func (c Config) JournalPath() string {
	return filepath.Join(xdg.StateDir(), "journal.json")
}

// ResolvedProjectRoots expands and de-duplicates the configured roots.
func (c Config) ResolvedProjectRoots() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range c.ProjectRoots {
		p := filepath.Clean(xdg.Expand(r))
		if seen[p] {
			continue
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// IsPruned reports whether a directory name should never be descended into.
func (c Config) IsPruned(name string) bool {
	for _, p := range c.Prune {
		if p == name {
			return true
		}
	}
	return false
}

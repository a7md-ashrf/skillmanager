// Package xdg resolves config, state and cache directories in an XDG-ish way
// on every platform skillmanager runs on.
package xdg

import (
	"os"
	"path/filepath"
	"strings"
)

// Home returns the user's home directory.
func Home() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	return "."
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func ConfigHome() string { return envOr("XDG_CONFIG_HOME", filepath.Join(Home(), ".config")) }
func StateHome() string  { return envOr("XDG_STATE_HOME", filepath.Join(Home(), ".local", "state")) }
func CacheHome() string  { return envOr("XDG_CACHE_HOME", filepath.Join(Home(), ".cache")) }

// ConfigDir is where skillmanager looks for its own configuration.
func ConfigDir() string { return filepath.Join(ConfigHome(), "skillmanager") }

// ConfigFile is the user configuration file.
func ConfigFile() string { return filepath.Join(ConfigDir(), "config.toml") }

// ProvidersFile optionally extends or overrides the embedded provider list.
func ProvidersFile() string { return filepath.Join(ConfigDir(), "providers.toml") }

// StateDir holds the quarantine and its journal.
func StateDir() string { return filepath.Join(StateHome(), "skillmanager") }

// CacheDir holds the scan cache.
func CacheDir() string { return filepath.Join(CacheHome(), "skillmanager") }

// Expand resolves a leading "~" to the user's home directory.
func Expand(p string) string {
	switch {
	case p == "":
		return p
	case p == "~":
		return Home()
	case strings.HasPrefix(p, "~/"), strings.HasPrefix(p, `~\`):
		return filepath.Join(Home(), p[2:])
	default:
		return p
	}
}

// Collapse replaces the home prefix with "~" for display.
func Collapse(home, p string) string {
	if home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + string(filepath.Separator) + p[len(home)+1:]
	}
	return p
}

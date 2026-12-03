// Package skill holds the core model for an agent skill.
package skill

import (
	"fmt"
	"path/filepath"
	"time"
)

// Scope is where a skill lives: for the user, for one project, or for the
// machine (admin).
type Scope string

const (
	ScopeUser    Scope = "user"
	ScopeProject Scope = "project"
	ScopeAdmin   Scope = "admin"
)

// Label is a human-readable scope name.
func (s Scope) Label() string {
	switch s {
	case ScopeUser:
		return "user"
	case ScopeProject:
		return "project"
	case ScopeAdmin:
		return "admin"
	}
	return string(s)
}

// Disabled marks a skill that currently sits in the quarantine.
type Disabled struct {
	EntryID    string    `json:"entry_id"`
	StorePath  string    `json:"store_path"`
	DisabledAt time.Time `json:"disabled_at"`
	State      string    `json:"state"` // pending|disabled|restoring|damaged
}

// Skill is one discoverable agent skill: a SKILL.md inside its own directory,
// or a bare Markdown file at the root of a skills directory.
type Skill struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Dir         string    `json:"dir"`
	Entry       string    `json:"entry"`
	SourceKey   string    `json:"source_key"`
	Provider    string    `json:"provider"`
	Scope       Scope     `json:"scope"`
	Project     string    `json:"project,omitempty"`
	Enabled     bool      `json:"enabled"`
	IsFile      bool      `json:"file"`
	ModTime     time.Time `json:"mod_time"`
	Files       int       `json:"files"`
	Bytes       int64     `json:"bytes"`
	Symlink     bool      `json:"symlink,omitempty"` // the skill item is a symlink; the link is managed, not its target
	Warnings    []string  `json:"warnings,omitempty"`
	Disabled    *Disabled `json:"disabled,omitempty"`
}

// ID is stable across scans and encodes everything needed to find it again.
func (s Skill) ID() string {
	return fmt.Sprintf("%s|%s|%s|%s", s.Scope, s.Provider, s.SourceKey, s.Name)
}

// ItemPath is the filesystem object a toggle moves (the skill dir, or the
// Markdown file for file-form skills).
func (s Skill) ItemPath() string {
	if s.IsFile {
		return s.Entry
	}
	return s.Dir
}

// DirName is the basename of the skill directory, handy for display.
func (s Skill) DirName() string {
	return filepath.Base(s.Dir)
}

// SourceKey builds the identity of a source directory. It is stored in the
// journal, so it must stay stable: scope + absolute path. Provider is not part
// of it because several agents share one directory.
func SourceKey(scope Scope, path string) string {
	return fmt.Sprintf("%s:%s", scope, filepath.Clean(path))
}

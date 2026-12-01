// Package journal is the durable record of every skill skillmanager has switched
// off. It is the only source of truth for "where did that directory go", so a
// toggle is always reversible even after a crash or a reboot.
package journal

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"sync"
	"time"

	"skillmanager/internal/fsx"
	"skillmanager/internal/skill"
)

// ErrNotFound is returned when a journal entry does not exist.
var ErrNotFound = errors.New("journal entry not found")

// Entry records one quarantined skill.
type Entry struct {
	ID         string      `json:"id"`
	SkillName  string      `json:"skill_name"`
	SourceKey  string      `json:"source_key"`
	Provider   string      `json:"provider"`
	Scope      skill.Scope `json:"scope"`
	Project    string      `json:"project,omitempty"`
	OriginPath string      `json:"origin_path"`
	StorePath  string      `json:"store_path"`
	Strategy   string      `json:"strategy"`
	Kind       string      `json:"kind"` // "dir" or "file"
	Symlink    bool        `json:"symlink"`
	Files      int         `json:"files"`
	Bytes      int64       `json:"bytes"`
	DisabledAt time.Time   `json:"disabled_at"`
	// Fingerprint is the fsx.HashTree value taken at disable time; Enable
	// verifies the quarantined copy still matches before restoring.
	Fingerprint string `json:"fingerprint,omitempty"`
}

type fileFormat struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Store is a small JSON-backed journal, safe for concurrent use.
type Store struct {
	path    string
	mu      sync.Mutex
	entries []Entry
}

// Open loads the journal at path, creating an empty one in memory if the file
// does not exist yet.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		return nil, err
	}
	s.entries = ff.Entries
	return s, nil
}

// Path is the file backing the store.
func (s *Store) Path() string { return s.path }

// All returns a copy of every entry, newest first.
func (s *Store) All() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, len(s.entries))
	copy(out, s.entries)
	sort.SliceStable(out, func(i, j int) bool { return out[i].DisabledAt.After(out[j].DisabledAt) })
	return out
}

// ByName returns entries for a skill name, optionally filtered by scope.
func (s *Store) ByName(name string, scope skill.Scope) []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Entry
	for _, e := range s.entries {
		if e.SkillName != name {
			continue
		}
		if scope != "" && e.Scope != scope {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Get finds an entry by id.
func (s *Store) Get(id string) (Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.ID == id {
			return e, nil
		}
	}
	return Entry{}, ErrNotFound
}

// Add appends an entry and persists the journal. The in-memory list is only
// updated after the on-disk write succeeds.
func (s *Store) Add(e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]Entry, len(s.entries), len(s.entries)+1)
	copy(next, s.entries)
	replaced := false
	for i, existing := range next {
		if existing.ID == e.ID {
			next[i] = e
			replaced = true
			break
		}
	}
	if !replaced {
		next = append(next, e)
	}
	if err := s.saveLocked(next); err != nil {
		return err
	}
	s.entries = next
	return nil
}

// Remove drops an entry and persists the journal. The in-memory list is only
// updated after the on-disk write succeeds.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, e := range s.entries {
		if e.ID == id {
			next := make([]Entry, 0, len(s.entries)-1)
			next = append(next, s.entries[:i]...)
			next = append(next, s.entries[i+1:]...)
			if err := s.saveLocked(next); err != nil {
				return err
			}
			s.entries = next
			return nil
		}
	}
	return nil
}

func (s *Store) saveLocked(entries []Entry) error {
	data, err := json.MarshalIndent(fileFormat{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsx.WriteFileAtomic(s.path, data, 0o644)
}

// Package journal is the durable record of every skill skillmanager has switched
// off. It is the only source of truth for "where did that directory go", so a
// toggle is always reversible even after a crash or a reboot.
//
// Every read-modify-write runs under an in-process mutex plus a cross-process
// advisory lock on a sibling journal.lock file, reloads the current file, and
// writes atomically (temp + fsync + rename + dir fsync). Entries are never
// cached indefinitely: reads always reflect the current file. A two-phase
// state machine (pending/disabled/restoring/damaged) plus Recover makes an
// interrupted toggle reconcilable instead of stranding a skill.
package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"skillmanager/internal/fsx"
	"skillmanager/internal/lockfile"
	"skillmanager/internal/skill"
)

// ErrNotFound is returned when a journal entry does not exist.
var ErrNotFound = errors.New("journal entry not found")

// Version is the journal file schema version this binary reads and writes.
const Version = 2

// Entry states. A v1 file has no state; migration treats it as disabled.
const (
	StatePending   = "pending"   // disable started; the move may or may not have happened
	StateDisabled  = "disabled"  // move verified; the entry is authoritative
	StateRestoring = "restoring" // enable started
	StateDamaged   = "damaged"   // inconsistent; never auto-restored
)

// Entry records one quarantined skill.
type Entry struct {
	ID          string      `json:"id"`
	State       string      `json:"state"`
	SkillName   string      `json:"skill_name"`
	Description string      `json:"description,omitempty"`
	SourceKey   string      `json:"source_key"`
	SourcePath  string      `json:"source_path,omitempty"`
	Provider    string      `json:"provider"`
	Scope       skill.Scope `json:"scope"`
	Project     string      `json:"project,omitempty"`
	OriginPath  string      `json:"origin_path"`
	StorePath   string      `json:"store_path"`
	Strategy    string      `json:"strategy"`
	Kind        string      `json:"kind"` // "dir" or "file"
	Symlink     bool        `json:"symlink"`
	Files       int         `json:"files"`
	Bytes       int64       `json:"bytes"`
	// Fingerprint is the fsx.HashTree value taken at disable time; Enable
	// verifies the quarantined copy still matches before restoring. Empty
	// means "unverified" (a v1 entry that never recorded one).
	Fingerprint string    `json:"fingerprint,omitempty"`
	ModTime     time.Time `json:"mod_time,omitempty"`
	DisabledAt  time.Time `json:"disabled_at"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

// SourcePathOf returns the source directory recorded for an entry, preferring
// the explicit SourcePath and falling back to parsing SourceKey. This replaces
// guessing Dir(Dir(OriginPath)).
func (e Entry) SourcePathOf() string {
	if e.SourcePath != "" {
		return e.SourcePath
	}
	return SourcePathFromKey(e.SourceKey)
}

// SourcePathFromKey pulls the absolute path out of a "<scope>:<path>" key.
func SourcePathFromKey(key string) string {
	if i := strings.Index(key, ":"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// EffectiveState returns the entry state, defaulting to disabled.
func (e Entry) EffectiveState() string {
	if e.State == "" {
		return StateDisabled
	}
	return e.State
}

type fileFormat struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

// Store is a small JSON-backed journal, safe for concurrent use across
// goroutines and across processes.
type Store struct {
	path        string
	lockPath    string
	lockTimeout time.Duration
	mu          sync.Mutex
}

// Open loads and validates the journal at path. A missing file is an empty
// journal. Unknown versions are rejected. A v1 file is accepted and migrated
// in memory (and written back as v2 on the next mutation, after writing a
// one-time journal.v1.bak).
func Open(path string) (*Store, error) {
	s := &Store{path: path, lockPath: lockFileFor(path), lockTimeout: lockfile.DefaultTimeout}
	if _, err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func lockFileFor(journalPath string) string {
	return filepath.Join(filepath.Dir(journalPath), "journal.lock")
}

// Path is the file backing the store.
func (s *Store) Path() string { return s.path }

// LockPath is the cross-process lock file guarding the journal.
func (s *Store) LockPath() string { return s.lockPath }

// FileVersion returns the schema version currently on disk (0 if no file).
func (s *Store) FileVersion() int {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return 0
	}
	var ff fileFormat
	if json.Unmarshal(data, &ff) != nil {
		return 0
	}
	return ff.Version
}

// load reads and validates the current file. No locking; callers hold what
// they need. Unknown versions are rejected rather than silently interpreted.
func (s *Store) load() ([]Entry, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		return nil, fmt.Errorf("journal %s: %w", s.path, err)
	}
	switch ff.Version {
	case 1, Version:
	default:
		return nil, fmt.Errorf("journal %s: unsupported version %d (this binary supports 1 and %d)", s.path, ff.Version, Version)
	}
	entries := make([]Entry, 0, len(ff.Entries))
	for _, e := range ff.Entries {
		entries = append(entries, migrateEntry(e))
	}
	return entries, nil
}

func migrateEntry(e Entry) Entry {
	if e.State == "" {
		e.State = StateDisabled
	}
	if e.SourcePath == "" {
		e.SourcePath = SourcePathFromKey(e.SourceKey)
	}
	return e
}

// All returns a copy of every entry, newest first, reading the current file.
func (s *Store) All() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.load()
	if err != nil {
		return nil
	}
	out := append([]Entry(nil), entries...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].DisabledAt.After(out[j].DisabledAt) })
	return out
}

// ByName returns entries for a skill name, optionally filtered by scope.
func (s *Store) ByName(name string, scope skill.Scope) []Entry {
	var out []Entry
	for _, e := range s.All() {
		if !strings.EqualFold(e.SkillName, name) {
			continue
		}
		if scope != "" && e.Scope != scope {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ResolveLegacyStorePaths rewrites relative StorePath values to absolute paths
// when a quarantined copy can be found. Existing damaged entries are not
// auto-repaired. roots are optional extra legacy bases (for example the
// quarantine root); the current working directory and journal directory are
// always tried. Nothing is moved or deleted.
func (s *Store) ResolveLegacyStorePaths(fsys fsx.FS, roots ...string) error {
	return s.WithLock(func(tx *Tx) error {
		for _, e := range tx.Entries() {
			if e.StorePath == "" || filepath.IsAbs(e.StorePath) || e.EffectiveState() == StateDamaged {
				continue
			}
			if resolved := resolveLegacyStorePath(fsys, s.path, e.StorePath, roots...); resolved != "" {
				e.StorePath = resolved
				e.UpdatedAt = time.Now().UTC()
				if err := tx.Put(e); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func resolveLegacyStorePath(fsys fsx.FS, journalPath, store string, roots ...string) string {
	store = filepath.Clean(store)
	var candidates []string
	add := func(p string) {
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		p = filepath.Clean(p)
		for _, existing := range candidates {
			if existing == p {
				return
			}
		}
		candidates = append(candidates, p)
	}
	add(store)
	if cwd, err := os.Getwd(); err == nil {
		add(filepath.Join(cwd, store))
	}
	add(filepath.Join(filepath.Dir(journalPath), store))
	for _, root := range roots {
		if root == "" {
			continue
		}
		add(filepath.Join(root, store))
		add(filepath.Join(filepath.Dir(root), store))
	}
	for _, candidate := range candidates {
		if fsx.Exists(fsys, candidate) {
			return candidate
		}
	}
	return ""
}

// Damaged returns entries currently marked damaged, newest first.
func (s *Store) Damaged() []Entry {
	var out []Entry
	for _, e := range s.All() {
		if e.EffectiveState() == StateDamaged {
			out = append(out, e)
		}
	}
	return out
}

// Get finds an entry by id, reading the current file.
func (s *Store) Get(id string) (Entry, error) {
	for _, e := range s.All() {
		if e.ID == id {
			return e, nil
		}
	}
	return Entry{}, ErrNotFound
}

// Tx is a held lock with a freshly loaded snapshot; mutations go through it.
type Tx struct {
	store   *Store
	entries []Entry
}

// Entries returns the freshly loaded snapshot (a copy).
func (tx *Tx) Entries() []Entry { return append([]Entry(nil), tx.entries...) }

// Put adds or replaces an entry (matching by id) and persists immediately.
func (tx *Tx) Put(e Entry) error {
	e.UpdatedAt = time.Now().UTC()
	next := make([]Entry, 0, len(tx.entries)+1)
	replaced := false
	for _, existing := range tx.entries {
		if existing.ID == e.ID {
			next = append(next, e)
			replaced = true
			continue
		}
		next = append(next, existing)
	}
	if !replaced {
		next = append(next, e)
	}
	if err := tx.store.saveLocked(next); err != nil {
		return err
	}
	tx.entries = next
	return nil
}

// Delete removes an entry by id and persists immediately.
func (tx *Tx) Delete(id string) error {
	next := make([]Entry, 0, len(tx.entries))
	found := false
	for _, e := range tx.entries {
		if e.ID == id {
			found = true
			continue
		}
		next = append(next, e)
	}
	if !found {
		return nil
	}
	if err := tx.store.saveLocked(next); err != nil {
		return err
	}
	tx.entries = next
	return nil
}

// WithLock acquires the in-process mutex and the cross-process file lock,
// reloads the journal from disk, runs fn, and releases everything. A journal
// write can never happen without holding the lock. fn's error is returned and
// nothing more is written. The lock is held across any filesystem work fn does,
// so a multi-step toggle is atomic with respect to other writers.
func (s *Store) WithLock(fn func(tx *Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := lockfile.Lock(s.lockPath, s.lockTimeout)
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()
	entries, err := s.load()
	if err != nil {
		return err
	}
	tx := &Tx{store: s, entries: entries}
	return fn(tx)
}

func (s *Store) maybeBackupV1() {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var ff fileFormat
	if json.Unmarshal(data, &ff) != nil || ff.Version != 1 {
		return
	}
	bak := filepath.Join(filepath.Dir(s.path), "journal.v1.bak")
	if _, err := os.Stat(bak); err == nil {
		return // one-time backup
	}
	_ = os.WriteFile(bak, data, 0o644)
}

// Add appends (or replaces by id) and persists, under the lock, reloading
// first. The on-disk list is only updated after the write succeeds.
func (s *Store) Add(e Entry) error {
	return s.WithLock(func(tx *Tx) error { return tx.Put(e) })
}

// Remove drops an entry and persists, under the lock, reloading first.
func (s *Store) Remove(id string) error {
	return s.WithLock(func(tx *Tx) error { return tx.Delete(id) })
}

func (s *Store) saveLocked(entries []Entry) error {
	// Preserve a v1 original once before rewriting it as v2.
	s.maybeBackupV1()
	data, err := json.MarshalIndent(fileFormat{Version: Version, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsx.WriteFileAtomic(s.path, data, 0o644)
}

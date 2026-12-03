// Package toggle switches skills off and on by moving them into a quarantine
// and back. Nothing is ever deleted. Every move is verified by content hash,
// journaled durably (two-phase: intent before the move, finalize after
// verification), guarded by a cross-process journal lock, and fully reversible.
package toggle

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"skillmanager/internal/fsx"
	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
	"skillmanager/internal/xdg"
)

// Toggler performs reversible enable/disable operations.
type Toggler struct {
	FS    fsx.FS
	Store *journal.Store
	// Root is the quarantine directory (default ~/.local/state/skillmanager/disabled).
	Root string
}

// New builds a toggler rooted at root. The root is normalized to an absolute
// path so journal entries are not cwd-dependent.
func New(f fsx.FS, store *journal.Store, root string) *Toggler {
	if root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
		root = filepath.Clean(root)
	}
	return &Toggler{FS: f, Store: store, Root: root}
}

// ErrExists means something is already at the destination path.
type ErrExists struct{ Path string }

func (e ErrExists) Error() string { return e.Path + " already exists" }

// ErrDamaged means the quarantined copy is missing, altered, or inconsistent;
// both copies are kept and nothing is restored. Run `skillmanager doctor`.
type ErrDamaged struct {
	EntryID string
	Detail  string
}

func (e ErrDamaged) Error() string {
	return fmt.Sprintf("journal entry %s is damaged: %s (nothing restored; see `skillmanager doctor`)", e.EntryID, e.Detail)
}

// StorePath returns the deterministic quarantine destination for sk.
func (t *Toggler) StorePath(sk skill.Skill) string { return t.storePath(sk) }

// CheckDisable performs every discovery and conflict check Disable does,
// without moving anything (for --dry-run). Returns the destination path.
func (t *Toggler) CheckDisable(sk skill.Skill) (string, error) {
	if !sk.Enabled {
		return "", fmt.Errorf("%s is already disabled", sk.Name)
	}
	item := sk.ItemPath()
	fi, err := t.FS.Lstat(item)
	if err != nil {
		return "", fmt.Errorf("cannot stat %s: %w", item, err)
	}
	if !sk.IsFile && fi.Mode().Perm()&0o200 == 0 {
		return "", fmt.Errorf("%s is read-only", item)
	}
	if parent := filepath.Dir(item); !t.FS.Writable(parent) {
		return "", fmt.Errorf("parent of %s is read-only", item)
	}
	if fsx.Exists(t.FS, t.Root) && !t.FS.Writable(t.Root) {
		return "", fmt.Errorf("quarantine %s is read-only", t.Root)
	}
	wantHP, err := fsx.HashTree(t.FS, item)
	if err != nil {
		return "", err
	}
	dst := t.storePath(sk)
	if fsx.Exists(t.FS, dst) {
		gotHP, _ := fsx.HashTree(t.FS, dst)
		if gotHP != wantHP {
			return "", fmt.Errorf("quarantine already holds a different %s at %s; run `skillmanager restore --all` first", sk.Name, dst)
		}
		return "", ErrExists{Path: dst}
	}
	return dst, nil
}

// CheckEnable performs Enable's checks without moving anything (for --dry-run).
func (t *Toggler) CheckEnable(e journal.Entry) error {
	if e.EffectiveState() == journal.StateDamaged {
		return ErrDamaged{EntryID: e.ID, Detail: "entry is marked damaged"}
	}
	if resolved := t.resolveStorePath(e); resolved != "" {
		e.StorePath = resolved
	}
	if !fsx.Exists(t.FS, e.StorePath) {
		return ErrDamaged{EntryID: e.ID, Detail: "quarantined copy is missing: " + e.StorePath}
	}
	if fsx.Exists(t.FS, e.OriginPath) {
		return fmt.Errorf("%s already exists; refusing to overwrite", e.OriginPath)
	}
	if e.Fingerprint != "" {
		got, err := fsx.HashTree(t.FS, e.StorePath)
		if err != nil {
			return ErrDamaged{EntryID: e.ID, Detail: err.Error()}
		}
		if got != e.Fingerprint {
			return ErrDamaged{EntryID: e.ID, Detail: "quarantined copy no longer matches its recorded fingerprint"}
		}
	}
	return nil
}

// Disable moves a skill out of its source directory into the quarantine,
// recording a pending intent before the move and marking it disabled only
// after the move is verified. All steps run under the journal lock.
func (t *Toggler) Disable(sk skill.Skill) (journal.Entry, error) {
	if !sk.Enabled {
		return journal.Entry{}, fmt.Errorf("%s is already disabled", sk.Name)
	}
	item := sk.ItemPath()
	fi, err := t.FS.Lstat(item)
	if err != nil {
		return journal.Entry{}, fmt.Errorf("cannot stat %s: %w", item, err)
	}
	kind := "dir"
	if sk.IsFile {
		kind = "file"
	}
	// Read-only refusal BEFORE any move. A directory keeps an owner-write
	// requirement; a file-form skill only needs its PARENT writable (a read-
	// only 0o444 .md in a writable dir is movable). fsx.Writable reflects
	// uid/gid/ACLs + platform behavior.
	if kind == "dir" && fi.Mode().Perm()&0o200 == 0 {
		return journal.Entry{}, fmt.Errorf("%s is read-only", item)
	}
	// Moving an item out requires write on its PARENT, not on the item itself;
	// and the quarantine destination must be writable.
	if parent := filepath.Dir(item); !t.FS.Writable(parent) {
		return journal.Entry{}, fmt.Errorf("parent of %s is read-only", item)
	}
	if fsx.Exists(t.FS, t.Root) && !t.FS.Writable(t.Root) {
		return journal.Entry{}, fmt.Errorf("quarantine %s is read-only", t.Root)
	}
	files, bytes, _ := fsx.TreeSize(t.FS, item)
	wantHP, err := fsx.HashTree(t.FS, item)
	if err != nil {
		return journal.Entry{}, err
	}

	dst := t.storePath(sk)
	id := fsx.ShortHash(sk.SourceKey, item)

	entry := journal.Entry{
		ID:          id,
		State:       journal.StatePending,
		SkillName:   sk.Name,
		Description: sk.Description,
		SourceKey:   sk.SourceKey,
		SourcePath:  journal.SourcePathFromKey(sk.SourceKey),
		Provider:    sk.Provider,
		Scope:       sk.Scope,
		Project:     sk.Project,
		OriginPath:  item,
		StorePath:   dst,
		Kind:        kind,
		Symlink:     fi.Mode()&os.ModeSymlink != 0,
		Files:       files,
		Bytes:       bytes,
		Fingerprint: wantHP,
		ModTime:     sk.ModTime,
		DisabledAt:  time.Now().UTC(),
	}

	err = t.Store.WithLock(func(tx *journal.Tx) error {
		// Refuse collisions honestly, re-checking on the freshly loaded state.
		if fsx.Exists(t.FS, dst) {
			gotHP, _ := fsx.HashTree(t.FS, dst)
			if gotHP != wantHP {
				return fmt.Errorf("quarantine already holds a different %s at %s; run `skillmanager restore --all` first", sk.Name, dst)
			}
			return ErrExists{Path: dst}
		}

		// Phase 1: durable intent.
		if err := tx.Put(entry); err != nil {
			return fmt.Errorf("could not record intent, nothing moved: %w", err)
		}

		// Phase 2: move + verify. Any failure rolls the filesystem back and
		// clears the intent.
		strategy, err := fsx.Move(t.FS, item, dst)
		if err != nil {
			_ = tx.Delete(entry.ID)
			return err
		}
		rollback := func() {
			_, _ = fsx.Move(t.FS, dst, item)
			_ = tx.Delete(entry.ID)
		}
		if fsx.Exists(t.FS, item) {
			rollback()
			return fmt.Errorf("move left %s in place; aborted", item)
		}
		if strategy == "copy" {
			// Cross-device copy: fsx.Move already verified HashTree(src)==
			// HashTree(dst) before removing source; still confirm explicitly
			// (defense in depth) — NOT a redundant re-hash for atomic rename.
			got, err := fsx.HashTree(t.FS, dst)
			if err != nil || got != wantHP {
				rollback()
				return fmt.Errorf("content check failed after moving %s; rolled back", sk.Name)
			}
		}
		// atomic rename cannot corrupt; origin-gone + intent fingerprint + a
		// verified store (rechecked on Enable) suffice. wantHP still recorded.

		// Phase 3: finalize.
		entry.State = journal.StateDisabled
		entry.Strategy = strategy
		if err := tx.Put(entry); err != nil {
			rollback()
			return fmt.Errorf("could not record the change, rolled back: %w", err)
		}
		return nil
	})
	if err != nil {
		return journal.Entry{}, err
	}
	entry.State = journal.StateDisabled
	return entry, nil
}

// Enable moves a quarantined skill back to where it came from. The quarantined
// copy must exist, match its recorded fingerprint, and the origin path must not
// already exist (something may have reappeared — refusing protects it). The
// move itself is verified by fsx. Entry removal happens only after a verified
// move, under the lock.
func (t *Toggler) Enable(e journal.Entry) error {
	id := e.ID
	return t.Store.WithLock(func(tx *journal.Tx) error {
		// Reload the authoritative entry under the lock: another process may
		// have changed it since the caller read it.
		if cur, ok := findEntry(tx.Entries(), id); ok {
			e = cur
		}
		if e.EffectiveState() == journal.StateDamaged {
			return ErrDamaged{EntryID: e.ID, Detail: "entry is marked damaged; inspect with `skillmanager doctor`; nothing restored"}
		}
		if resolved := t.resolveStorePath(e); resolved != "" {
			e.StorePath = resolved
		}
		if !fsx.Exists(t.FS, e.StorePath) {
			return ErrDamaged{EntryID: e.ID, Detail: "quarantined copy is missing: " + e.StorePath}
		}
		// Symlinked-dir integrity: we manage the link, not its target. If the
		// symlink's target (or its SKILL.md) vanished while disabled, refuse —
		// restoring would create a dangling link. Keep both, keep journal.
		if !skillResolvable(t.FS, e) {
			return ErrDamaged{EntryID: e.ID, Detail: "symlinked skill target no longer resolves; nothing restored"}
		}
		if fsx.Exists(t.FS, e.OriginPath) {
			return fmt.Errorf("%s already exists; refusing to overwrite", e.OriginPath)
		}
		// Integrity: a corrupted quarantine is refused; both copies are kept.
		if e.Fingerprint != "" {
			got, err := fsx.HashTree(t.FS, e.StorePath)
			if err != nil {
				return ErrDamaged{EntryID: e.ID, Detail: err.Error()}
			}
			if got != e.Fingerprint {
				return ErrDamaged{EntryID: e.ID, Detail: "quarantined copy no longer matches its recorded fingerprint"}
			}
		}

		// Phase 1: mark restoring (durable intent).
		e.State = journal.StateRestoring
		if err := tx.Put(e); err != nil {
			return fmt.Errorf("could not record restore intent, nothing moved: %w", err)
		}

		// Phase 2: move back + verify.
		if err := t.FS.MkdirAll(filepath.Dir(e.OriginPath), 0o755); err != nil {
			e.State = journal.StateDisabled
			_ = tx.Put(e)
			return err
		}
		if parent := filepath.Dir(e.OriginPath); !t.FS.Writable(parent) {
			e.State = journal.StateDisabled
			_ = tx.Put(e)
			return fmt.Errorf("origin parent %s is read-only; refusing to restore", parent)
		}
		if _, err := fsx.Move(t.FS, e.StorePath, e.OriginPath); err != nil {
			e.State = journal.StateDisabled
			_ = tx.Put(e)
			return err
		}

		// Phase 3: remove the entry; prune emptied quarantine folders.
		if err := tx.Delete(e.ID); err != nil {
			return fmt.Errorf("restored %s but could not clear journal entry: %w", e.OriginPath, err)
		}
		t.pruneEmpty(filepath.Dir(e.StorePath))
		return nil
	})
}

// skillResolvable checks the item in the quarantine still resolves: for a
// symlinked-dir skill the target exists and its SKILL.md is readable; for a
// directory-form skill SKILL.md exists. Never moves the target.
func skillResolvable(fsys fsx.FS, e journal.Entry) bool {
	// file-form skills are a single movable file/symlink; presence suffices.
	if e.Kind == "file" {
		return fsx.Exists(fsys, e.StorePath)
	}
	// directory-form: SKILL.md must resolve (through a symlink if it is one).
	if !fsx.Exists(fsys, filepath.Join(e.StorePath, "SKILL.md")) {
		// symlinked-dir: StorePath is a link; check target resolution
		if fi, err := fsys.Lstat(e.StorePath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			return false
		}
		if _, err := fsys.Stat(e.StorePath); err != nil {
			return false
		}
		return fsx.Exists(fsys, filepath.Join(e.StorePath, "SKILL.md"))
	}
	return true
}

func (t *Toggler) resolveStorePath(e journal.Entry) string {
	if e.StorePath == "" {
		return ""
	}
	if filepath.IsAbs(e.StorePath) {
		return filepath.Clean(e.StorePath)
	}
	store := filepath.Clean(e.StorePath)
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
	add(filepath.Join(t.Root, store))
	add(filepath.Join(filepath.Dir(t.Root), store))
	if t.Store != nil {
		add(filepath.Join(filepath.Dir(t.Store.Path()), store))
	}
	for _, candidate := range candidates {
		if fsx.Exists(t.FS, candidate) {
			return candidate
		}
	}
	return ""
}

func findEntry(entries []journal.Entry, id string) (journal.Entry, bool) {
	for _, e := range entries {
		if e.ID == id {
			return e, true
		}
	}
	return journal.Entry{}, false
}

// RestoreAll enables every journal entry, reporting per-entry failures instead
// of stopping at the first one. Damaged entries are reported and skipped;
// nothing is auto-repaired.
func (t *Toggler) RestoreAll() (restored int, errs []error) {
	for _, e := range t.Store.All() {
		if e.EffectiveState() == journal.StateDamaged {
			errs = append(errs, fmt.Errorf("%s: damaged entry not auto-restored (see `skillmanager doctor`)", e.SkillName))
			continue
		}
		if err := t.Enable(e); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.SkillName, err))
			continue
		}
		restored++
	}
	return restored, errs
}

// storePath is deterministic and readable: quarantine/<scope>/<provider>/
// <source>-<hash>/<safe-name>-<short hash of item path>. The per-skill hash
// makes two same-named skills in one source land at distinct paths.
func (t *Toggler) storePath(sk skill.Skill) string {
	src := journal.SourcePathFromKey(sk.SourceKey)
	rel := xdg.Collapse(xdg.Home(), src)
	seg := fsx.SafeSegment(strings.NewReplacer(
		string(filepath.Separator), "-",
		"/", "-",
		"~", "home",
	).Replace(rel))
	if seg == "" || seg == "_" {
		seg = "source"
	}
	seg = fmt.Sprintf("%s-%s", seg, fsx.ShortHash(sk.SourceKey)[:6])
	leaf := fmt.Sprintf("%s-%s", fsx.SafeSegment(sk.Name), fsx.ShortHash(sk.ItemPath())[:6])
	return filepath.Join(
		t.Root,
		string(sk.Scope),
		fsx.SafeSegment(sk.Provider),
		seg,
		leaf,
	)
}

// pruneEmpty removes now-empty quarantine directories, never the root itself.
func (t *Toggler) pruneEmpty(dir string) {
	root := filepath.Clean(t.Root)
	for {
		dir = filepath.Clean(dir)
		if dir == root || !strings.HasPrefix(dir, root) {
			return
		}
		entries, err := t.FS.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := t.FS.RemoveAll(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

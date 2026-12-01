// Package toggle switches skills off and on by moving them into a quarantine
// and back. Nothing is ever deleted: every move is recorded in the journal
// first, verified by content hash, and fully reversible.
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

// New builds a toggler rooted at root.
func New(f fsx.FS, store *journal.Store, root string) *Toggler {
	return &Toggler{FS: f, Store: store, Root: root}
}

// ErrExists means something is already at the destination path.
type ErrExists struct{ Path string }

func (e ErrExists) Error() string { return e.Path + " already exists" }

// Disable moves a skill out of its source directory into the quarantine.
func (t *Toggler) Disable(sk skill.Skill) (journal.Entry, error) {
	if !sk.Enabled {
		return journal.Entry{}, fmt.Errorf("%s is already disabled", sk.Name)
	}
	item := sk.ItemPath()
	fi, err := t.FS.Lstat(item)
	if err != nil {
		return journal.Entry{}, fmt.Errorf("cannot stat %s: %w", item, err)
	}
	if fi.Mode().Perm()&0o200 == 0 {
		return journal.Entry{}, fmt.Errorf("%s is read-only", item)
	}
	kind := "dir"
	if !fi.IsDir() {
		kind = "file"
	}
	files, bytes, _ := fsx.TreeSize(t.FS, item)
	wantHP, err := fsx.HashTree(t.FS, item)
	if err != nil {
		return journal.Entry{}, err
	}

	dst := t.storePath(sk)
	if fsx.Exists(t.FS, dst) {
		gotHP, _ := fsx.HashTree(t.FS, dst)
		if gotHP != wantHP {
			return journal.Entry{}, fmt.Errorf("quarantine already holds a different %s at %s; run `skillmanager restore --all` first", sk.Name, dst)
		}
		return journal.Entry{}, ErrExists{Path: dst}
	}

	entry := journal.Entry{
		ID:         fsx.ShortHash(sk.SourceKey, sk.Name),
		SkillName:  sk.Name,
		SourceKey:  sk.SourceKey,
		Provider:   sk.Provider,
		Scope:      sk.Scope,
		Project:    sk.Project,
		OriginPath: item,
		StorePath:  dst,
		Kind:       kind,
		Symlink:    fi.Mode()&os.ModeSymlink != 0,
		Files:      files,
		Bytes:      bytes,
		DisabledAt: time.Now().UTC(),
	}

	strategy, err := fsx.Move(t.FS, item, dst)
	if err != nil {
		return journal.Entry{}, err
	}
	entry.Strategy = strategy

	// Verify the move before recording it: the point of no return is the
	// journal, not the rename.
	if fsx.Exists(t.FS, item) {
		_, _ = fsx.Move(t.FS, dst, item)
		return journal.Entry{}, fmt.Errorf("move left %s in place; aborted", item)
	}
	got, err := fsx.HashTree(t.FS, dst)
	if err != nil || got != wantHP {
		// Put it back exactly where it was.
		_, _ = fsx.Move(t.FS, dst, item)
		return journal.Entry{}, fmt.Errorf("content check failed after moving %s; rolled back", sk.Name)
	}
	if err := t.Store.Add(entry); err != nil {
		_, _ = fsx.Move(t.FS, dst, item)
		return journal.Entry{}, fmt.Errorf("could not record the change, rolled back: %w", err)
	}
	return entry, nil
}

// Enable moves a quarantined skill back to where it came from.
func (t *Toggler) Enable(e journal.Entry) error {
	if !fsx.Exists(t.FS, e.StorePath) {
		return fmt.Errorf("quarantined copy is missing: %s", e.StorePath)
	}
	if fsx.Exists(t.FS, e.OriginPath) {
		return fmt.Errorf("%s already exists; refusing to overwrite", e.OriginPath)
	}
	if err := t.FS.MkdirAll(filepath.Dir(e.OriginPath), 0o755); err != nil {
		return err
	}
	if _, err := fsx.Move(t.FS, e.StorePath, e.OriginPath); err != nil {
		return err
	}
	t.pruneEmpty(filepath.Dir(e.StorePath))
	return t.Store.Remove(e.ID)
}

// RestoreAll enables every journal entry, reporting per-entry failures instead
// of stopping at the first one.
func (t *Toggler) RestoreAll() (restored int, errs []error) {
	for _, e := range t.Store.All() {
		if err := t.Enable(e); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.SkillName, err))
			continue
		}
		restored++
	}
	return restored, errs
}

// storePath is deterministic and readable: quarantine/<scope>/<provider>/
// <source>-<hash>/<skill>.
func (t *Toggler) storePath(sk skill.Skill) string {
	src := sourcePath(sk.SourceKey)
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
	return filepath.Join(
		t.Root,
		string(sk.Scope),
		fsx.SafeSegment(sk.Provider),
		seg,
		fsx.SafeSegment(sk.Name),
	)
}

// sourcePath pulls the absolute path out of a "<scope>:<path>" source key.
func sourcePath(key string) string {
	if i := strings.Index(key, ":"); i >= 0 {
		return key[i+1:]
	}
	return key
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

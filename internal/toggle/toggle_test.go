package toggle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"skillmanager/internal/fsx"
	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
	"syscall"
)

func setup(t *testing.T) (*Toggler, string, string) {
	t.Helper()
	home := t.TempDir()
	state := filepath.Join(home, ".local", "state", "skillmanager")
	source := filepath.Join(home, ".claude", "skills")
	dir := filepath.Join(source, "git-release")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, body string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "SKILL.md"), "---\nname: git-release\ndescription: Release notes\n---\n\n# git-release\n")
	write(filepath.Join(dir, "scripts", "changelog.sh"), "#!/bin/sh\necho hi\n")
	write(filepath.Join(source, "review.md"), "# review\n")

	store, err := journal.Open(filepath.Join(state, "journal.json"))
	if err != nil {
		t.Fatal(err)
	}
	tg := New(fsx.New(), store, filepath.Join(state, "disabled"))
	return tg, source, dir
}

func dirSkill(dir, source string) skill.Skill {
	return skill.Skill{
		Name:      "git-release",
		Dir:       dir,
		Entry:     filepath.Join(dir, "SKILL.md"),
		SourceKey: skill.SourceKey(skill.ScopeUser, source),
		Provider:  "claude-code",
		Scope:     skill.ScopeUser,
		Enabled:   true,
	}
}

func fileSkill(source string) skill.Skill {
	entry := filepath.Join(source, "review.md")
	return skill.Skill{
		Name:      "review",
		Dir:       source,
		Entry:     entry,
		SourceKey: skill.SourceKey(skill.ScopeUser, source),
		Provider:  "claude-code",
		Scope:     skill.ScopeUser,
		Enabled:   true,
		IsFile:    true,
	}
}

func TestDisableEnableDirectoryRoundTrip(t *testing.T) {
	tg, source, dir := setup(t)
	before, err := fsx.HashTree(tg.FS, dir)
	if err != nil {
		t.Fatal(err)
	}

	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if entry.Kind != "dir" || entry.Files != 2 {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	if fsx.Exists(tg.FS, dir) {
		t.Fatal("skill dir still present after disable")
	}
	if !fsx.Exists(tg.FS, filepath.Join(entry.StorePath, "SKILL.md")) {
		t.Fatal("skill not in quarantine")
	}

	// The journal must survive a reopen.
	reopened, err := journal.Open(tg.Store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.All(); len(got) != 1 || got[0].ID != entry.ID {
		t.Fatalf("journal did not persist: %+v", got)
	}

	if err := tg.Enable(entry); err != nil {
		t.Fatalf("enable: %v", err)
	}
	after, err := fsx.HashTree(tg.FS, dir)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("tree changed across toggle: %s != %s", before, after)
	}
	if len(tg.Store.All()) != 0 {
		t.Fatal("journal not cleared after enable")
	}
}

func TestDisableIsRefusedForReadOnly(t *testing.T) {
	tg, source, dir := setup(t)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := tg.Disable(dirSkill(dir, source)); err == nil {
		t.Fatal("expected read-only refusal")
	}
	if !fsx.Exists(tg.FS, dir) {
		t.Fatal("read-only skill was moved anyway")
	}
}

func TestEnableRefusesToOverwrite(t *testing.T) {
	tg, source, dir := setup(t)
	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tg.Enable(entry); err == nil {
		t.Fatal("expected refusal when origin exists again")
	}
	if !fsx.Exists(tg.FS, entry.StorePath) {
		t.Fatal("quarantined copy vanished on a refused restore")
	}
}

func TestEnableRefusesMissingQuarantine(t *testing.T) {
	tg, source, dir := setup(t)
	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(entry.StorePath); err != nil {
		t.Fatal(err)
	}
	if err := tg.Enable(entry); err == nil {
		t.Fatal("expected error for missing quarantined copy")
	}
}

func TestFileSkillToggle(t *testing.T) {
	tg, source, _ := setup(t)
	sk := fileSkill(source)
	before, err := fsx.HashTree(tg.FS, sk.Entry)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := tg.Disable(sk)
	if err != nil {
		t.Fatalf("disable file skill: %v", err)
	}
	if entry.Kind != "file" {
		t.Fatalf("expected file kind, got %q", entry.Kind)
	}
	if fsx.Exists(tg.FS, sk.Entry) {
		t.Fatal("file still present after disable")
	}
	if err := tg.Enable(entry); err != nil {
		t.Fatalf("enable file skill: %v", err)
	}
	after, err := fsx.HashTree(tg.FS, sk.Entry)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("file content changed across toggle")
	}
}

func TestSourceKeyStable(t *testing.T) {
	dir := t.TempDir()
	if a, b := skill.SourceKey(skill.ScopeUser, dir), skill.SourceKey(skill.ScopeUser, dir+"/"); a != b {
		t.Fatalf("source key unstable: %q != %q", a, b)
	}
	if skill.SourceKey(skill.ScopeUser, dir) == skill.SourceKey(skill.ScopeProject, dir) {
		t.Fatal("scope must be part of the source key")
	}
}

func TestStorePathIsReadableAndUnique(t *testing.T) {
	tg, source, dir := setup(t)
	a := tg.storePath(dirSkill(dir, source))
	b := tg.storePath(fileSkill(source))
	if filepath.Dir(a) != filepath.Dir(b) {
		t.Fatalf("skills from one source should share a quarantine dir: %s vs %s", a, b)
	}
	// Leaves are readable but unique: <safe-name>-<short hash of item path>.
	if !strings.HasPrefix(filepath.Base(a), "git-release-") || !strings.HasPrefix(filepath.Base(b), "review-") {
		t.Fatalf("unexpected leaf names: %s %s", a, b)
	}
	if filepath.Base(a) == filepath.Base(b) {
		t.Fatalf("distinct skills share a quarantine leaf: %s", filepath.Base(a))
	}
	if len(tg.storePath(dirSkill(dir, source))) == 0 {
		t.Fatal("empty store path")
	}
}

func TestDisablePersistsFingerprint(t *testing.T) {
	tg, source, dir := setup(t)
	before, _ := fsx.HashTree(tg.FS, dir)
	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Fingerprint == "" {
		t.Fatal("fingerprint not recorded")
	}
	if entry.Fingerprint != before {
		t.Fatalf("fingerprint %s != pre-move %s", entry.Fingerprint, before)
	}
	// persisted in journal
	got, err := tg.Store.Get(entry.ID)
	if err != nil || got.Fingerprint != before {
		t.Fatalf("fingerprint not persisted: %+v %v", got, err)
	}
	if entry.State != "disabled" {
		t.Fatalf("state=%q", entry.State)
	}
}

func TestEnableRejectsCorruptQuarantine(t *testing.T) {
	tg, source, dir := setup(t)
	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatal(err)
	}
	// Corrupt one byte in the quarantine.
	if err := os.WriteFile(filepath.Join(entry.StorePath, "SKILL.md"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = tg.Enable(entry)
	if err == nil {
		t.Fatal("expected refusal of corrupt quarantine")
	}
	// Both copies kept; origin not restored.
	if !fsx.Exists(tg.FS, entry.StorePath) {
		t.Fatal("quarantined copy lost on refusal")
	}
	if fsx.Exists(tg.FS, dir) {
		t.Fatal("origin restored from corrupt quarantine")
	}
	if _, jerr := tg.Store.Get(entry.ID); jerr != nil {
		t.Fatal("journal entry dropped on damaged refusal")
	}
}

func TestFingerprintIncludesPermissionBits(t *testing.T) {
	tg, source, dir := setup(t)
	a, _ := fsx.HashTree(tg.FS, dir)
	if err := os.Chmod(filepath.Join(dir, "SKILL.md"), 0o777); err != nil {
		t.Fatal(err)
	}
	b, _ := fsx.HashTree(tg.FS, dir)
	if a == b {
		t.Fatal("changing only file mode did not change fingerprint")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c, _ := fsx.HashTree(tg.FS, dir)
	if b == c {
		t.Fatal("changing only directory mode did not change fingerprint")
	}
	_ = source
}

func TestSameNamedSkillsInOneSourceDistinctPaths(t *testing.T) {
	tg, source, _ := setup(t)
	// Two different directories, same frontmatter name, same source.
	d1 := filepath.Join(source, "one")
	d2 := filepath.Join(source, "two")
	for _, d := range []string{d1, d2} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: dup\n---\nx"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(dir string) (string, error) {
		sk := dirSkill(dir, source)
		sk.Name = "dup"
		e, err := tg.Disable(sk)
		return e.StorePath, err
	}
	p1, err := mk(d1)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := mk(d2)
	if err != nil {
		t.Fatalf("second same-named disable failed: %v", err)
	}
	if p1 == p2 {
		t.Fatalf("same-named skills share quarantine path %s", p1)
	}
	if len(tg.Store.All()) != 2 {
		t.Fatalf("journal entries=%d", len(tg.Store.All()))
	}
}

func TestSymlinkedDirectorySkillRoundTrip(t *testing.T) {
	tg, source, _ := setup(t)
	// A real skill in a dotfiles location, symlinked into the source.
	target := filepath.Join(filepath.Dir(source), "dotfiles", "gamma")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("---\nname: gamma\n---\n# g\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "gamma")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unsupported: " + err.Error())
	}
	sk := skill.Skill{Name: "gamma", Dir: link, Entry: filepath.Join(link, "SKILL.md"), SourceKey: skill.SourceKey(skill.ScopeUser, source), Provider: "claude-code", Scope: skill.ScopeUser, Enabled: true}
	entry, err := tg.Disable(sk)
	if err != nil {
		t.Fatalf("disable symlinked dir: %v", err)
	}
	if entry.Kind != "dir" {
		t.Fatalf("symlinked dir kind=%q want dir", entry.Kind)
	}
	if !entry.Symlink {
		t.Fatal("symlink flag not recorded")
	}
	if fsx.Exists(tg.FS, link) {
		t.Fatal("link not removed after disable")
	}
	// The dotfiles target is untouched.
	if !fsx.Exists(tg.FS, filepath.Join(target, "SKILL.md")) {
		t.Fatal("symlink target was moved!")
	}
	if err := tg.Enable(entry); err != nil {
		t.Fatalf("enable symlinked dir: %v", err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link not restored as symlink: %v", err)
	}
	tgt, _ := os.Readlink(link)
	if tgt != target {
		t.Fatalf("link target changed: %q", tgt)
	}
}

func TestSymlinkedFileSkillRoundTrip(t *testing.T) {
	tg, source, _ := setup(t)
	target := filepath.Join(filepath.Dir(source), "dotfiles", "note.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("# note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "note.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unsupported")
	}
	sk := skill.Skill{Name: "note", Dir: source, Entry: link, SourceKey: skill.SourceKey(skill.ScopeUser, source), Provider: "claude-code", Scope: skill.ScopeUser, Enabled: true, IsFile: true}
	entry, err := tg.Disable(sk)
	if err != nil {
		t.Fatalf("disable symlinked file: %v", err)
	}
	if entry.Kind != "file" {
		t.Fatalf("kind=%q want file", entry.Kind)
	}
	if !fsx.Exists(tg.FS, target) {
		t.Fatal("target moved")
	}
	if err := tg.Enable(entry); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("not restored as symlink")
	}
}

func TestDisableRenameStillVerifies(t *testing.T) {
	tg, source, dir := setup(t)
	before, _ := fsx.HashTree(tg.FS, dir)
	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Strategy != "rename" {
		t.Fatalf("strategy=%s", entry.Strategy)
	}
	if fsx.Exists(tg.FS, dir) {
		t.Fatal("origin still present")
	}
	if got, _ := fsx.HashTree(tg.FS, entry.StorePath); got != before {
		t.Fatal("fingerprint mismatch after rename")
	}
	if err := tg.Enable(entry); err != nil {
		t.Fatal(err)
	}
	after, _ := fsx.HashTree(tg.FS, dir)
	if before != after {
		t.Fatal("round trip not byte-identical")
	}
}

func TestDisableCopyFallbackStillVerifies(t *testing.T) {
	tg, source, dir := setup(t)
	// Force cross-device by swapping in an FS whose Rename always returns EXDEV.
	tg.FS = exdevFS{tg.FS}
	entry, err := tg.Disable(dirSkill(dir, source))
	if err != nil {
		t.Fatalf("copy fallback: %v", err)
	}
	if entry.Strategy != "copy" {
		t.Fatalf("strategy=%s want copy", entry.Strategy)
	}
	if !fsx.Exists(tg.FS, filepath.Join(entry.StorePath, "SKILL.md")) {
		t.Fatal("not copied")
	}
	if fsx.Exists(tg.FS, dir) {
		t.Fatal("source not removed after verified copy")
	}
}

func TestCorruptAfterMoveRollsBack(t *testing.T) {
	tg, source, dir := setup(t)
	// cross-device copy + a corrupted copy: verification fails + rollback.
	tg.FS = corruptCopyFS{FS: exdevFS{tg.FS}}
	_, err := tg.Disable(dirSkill(dir, source))
	if err == nil {
		t.Fatal("expected content check failure + rollback")
	}
	if !fsx.Exists(tg.FS, dir) {
		t.Fatal("not rolled back")
	}
	if len(tg.Store.All()) != 0 {
		t.Fatal("intent not cleared on rollback")
	}
}

type exdevFS struct{ fsx.FS }

func (e exdevFS) Rename(a, b string) error { return syscall.EXDEV }

type corruptCopyFS struct{ fsx.FS }

func (c corruptCopyFS) WriteFileAtomic(p string, data []byte, mode os.FileMode) error {
	if strings.HasSuffix(p, "SKILL.md") {
		data = append(data, []byte("CORRUPTED")...)
	}
	return c.FS.WriteFileAtomic(p, data, mode)
}

func TestDisableRefusedWhenParentNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses write perms")
	}
	tg, source, _ := setup(t)
	if err := os.Chmod(source, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(source, 0o755) })
	_, err := tg.Disable(dirSkill(filepath.Join(source, "git-release"), source))
	if err == nil {
		t.Fatal("expected read-only parent refusal")
	}
}

func TestFileSkillDisableWhenFileReadOnlyButParentWritable(t *testing.T) {
	tg, source, _ := setup(t)
	md := filepath.Join(source, "review.md")
	if err := os.Chmod(md, 0o444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(md, 0o644)
	entry, err := tg.Disable(fileSkill(source))
	if err != nil {
		t.Fatalf("0o444 file in writable dir should move: %v", err)
	}
	if err := tg.Enable(entry); err != nil {
		t.Fatal(err)
	}
}

func TestEnableRefusesSymlinkedDirWithMissingTarget(t *testing.T) {
	tg, source, _ := setup(t)
	target := filepath.Join(filepath.Dir(source), "dotfiles", "gamma")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("---\nname: gamma\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "gamma")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unsupported")
	}
	sk := skill.Skill{Name: "gamma", Dir: link, Entry: filepath.Join(link, "SKILL.md"), SourceKey: skill.SourceKey(skill.ScopeUser, source), Provider: "claude-code", Scope: skill.ScopeUser, Enabled: true}
	entry, err := tg.Disable(sk)
	if err != nil {
		t.Fatal(err)
	}
	// delete the target while disabled
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	err = tg.Enable(entry)
	if err == nil {
		t.Fatal("expected refusal of dangling symlink restore")
	}
	if !fsx.Exists(tg.FS, entry.StorePath) {
		t.Fatal("link lost on refusal")
	}
	if _, jerr := tg.Store.Get(entry.ID); jerr != nil {
		t.Fatal("journal dropped on refusal")
	}
	if fsx.Exists(tg.FS, link) {
		t.Fatal("origin created from dangling link")
	}
}

package toggle

import (
	"os"
	"path/filepath"
	"testing"

	"skillmanager/internal/fsx"
	"skillmanager/internal/journal"
	"skillmanager/internal/skill"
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
	if filepath.Base(a) != "git-release" || filepath.Base(b) != "review" {
		t.Fatalf("unexpected leaf names: %s %s", a, b)
	}
	if len(tg.storePath(dirSkill(dir, source))) == 0 {
		t.Fatal("empty store path")
	}
}

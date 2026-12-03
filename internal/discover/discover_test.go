package discover

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"skillmanager/internal/config"
	"skillmanager/internal/fsx"
)

func writeSkill(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + name + " does things\n---\n\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scanHome(t *testing.T, home string, cfg config.Config, ps *ProviderSet) string {
	t.Helper()
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	var names []string
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			names = append(names, sk.Name)
		}
	}
	return joinSorted(names)
}

func joinSorted(names []string) string {
	sort.Strings(names)
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ","
		}
		out += n
	}
	return out
}

// A skills root is found however deeply it is wrapped and however deep its
// grouping directories are. A standalone folder containing its own SKILL.md is
// also a one-skill source wherever it lives (unless agent-managed or claimed).
func TestUserScopeIsSearchedToTheBottom(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	writeSkill(t, filepath.Join(home, "scratch", "skills", "teams", "release"), "release")
	writeSkill(t, filepath.Join(home, "misc", "loose"), "loose")
	// The real shape: a skills root behind several folders of wrapping.
	writeSkill(t, filepath.Join(home, "work", "client", "app", "skills", "deploy"), "deploy")

	cfg := config.Default()
	cfg.ProjectRoots = nil

	got := scanHome(t, home, cfg, NewProviderSet(nil))
	want := "deploy,loose,release"
	if got != want {
		t.Fatalf("found %q, want %q", got, want)
	}
}

// Cursor keeps app-managed built-in skills in ~/.cursor/skills-cursor. Those
// folders contain SKILL.md, but they are not user skill roots and must not show
// up as "unclaimed" rows full of folders the user cannot manage.
func TestManagedSkillFoldersAreNotUnclaimed(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	writeSkill(t, filepath.Join(home, ".cursor", "skills-cursor", "create-rule"), "create-rule")
	writeSkill(t, filepath.Join(home, ".cursor", "skills-cursor", "create-skill"), "create-skill")

	cfg := config.Default()
	cfg.ProjectRoots = nil

	t.Setenv("HOME", home)
	// Real provider table: its managed_paths exclusions protect Cursor's
	// app-managed built-ins.
	ps, _, err := LoadProviders("")
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	if len(cat.Sources) != 0 {
		t.Fatalf("managed skill folders became sources: %+v", cat.Sources)
	}
}

// A repository wrapped in extra folders (projects/client/app) is still a
// project, and its skills are listed once, as project scope.
func TestWrappedProjectIsFoundOnce(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	repo := filepath.Join(home, "projects", "client", "app")
	writeSkill(t, filepath.Join(repo, ".claude", "skills", "proj-skill"), "proj-skill")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	ps := NewProviderSet([]Provider{{
		ID:           "claude-code",
		Name:         "Claude Code",
		UserPaths:    []string{"~/.claude/skills"},
		ProjectPaths: []string{".claude/skills"},
	}})
	cfg := config.Default()
	cfg.ProjectRoots = []string{filepath.Join(home, "projects")}

	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()

	roots := map[string]bool{}
	for _, p := range cat.Projects {
		roots[p.Root] = true
	}
	if !roots[repo] {
		t.Fatalf("wrapped repo %s not detected; projects: %+v", repo, cat.Projects)
	}

	seen := 0
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name != "proj-skill" {
				continue
			}
			seen++
			if src.Scope != "project" {
				t.Fatalf("proj-skill found as %s scope in %s", src.Scope, src.Display)
			}
		}
	}
	if seen != 1 {
		t.Fatalf("proj-skill listed %d times, want once", seen)
	}
}

// Disabled skills live in the quarantine; walking the home must not report them
// as new user skills.
func TestQuarantineIsNotRescanned(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

	quarantined := filepath.Join(home, ".local", "state", "skillmanager", "disabled", "user", "claude-code", "x", "gone")
	writeSkill(t, quarantined, "gone")

	cfg := config.Default()
	cfg.ProjectRoots = nil
	cfg.Prune = nil // force the walk to descend into .local if it can

	s := New(cfg, fsx.New(), NewProviderSet(nil))
	s.Home = home
	cat := s.Scan()

	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name == "gone" {
				t.Fatalf("quarantined skill rediscovered at %s", src.Path)
			}
		}
	}
}

func scanSources(t *testing.T, home string, cfg config.Config, ps *ProviderSet) []string {
	t.Helper()
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	var paths []string
	for _, src := range cat.Sources {
		paths = append(paths, src.Path)
	}
	return paths
}

func TestSymlinkedSkillDirectoryIsDiscovered(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	// real skill in dotfiles, symlinked into a claimed-style skills root
	target := filepath.Join(home, "dotfiles", "gamma")
	writeSkill(t, target, "gamma")
	skillsRoot := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(skillsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(skillsRoot, "gamma")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unsupported")
	}
	cfg := config.Default()
	cfg.ProjectRoots = nil
	cfg.HomeScanDepth = 0 // rely on provider claim of ~/.claude/skills
	ps := NewProviderSet([]Provider{{ID: "claude-code", UserPaths: []string{"~/.claude/skills"}}})
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	found := false
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name == "gamma" {
				found = true
				if !sk.Symlink {
					t.Fatalf("symlink not marked on %+v", sk)
				}
				if sk.ItemPath() != link {
					t.Fatalf("item path %s want link %s", sk.ItemPath(), link)
				}
			}
		}
	}
	if !found {
		t.Fatalf("symlinked skill not discovered: %+v", cat.Sources)
	}
}

func TestSymlinkedFileSkillIsDiscovered(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	skillsRoot := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(skillsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(home, "dotfiles", "note.md")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("---\nname: note\ndescription: x\n---\n# n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(skillsRoot, "note.md")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unsupported")
	}
	cfg := config.Default()
	cfg.ProjectRoots = nil
	ps := NewProviderSet([]Provider{{ID: "claude-code", UserPaths: []string{"~/.claude/skills"}}})
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name == "note" && sk.IsFile && sk.ItemPath() == link {
				return
			}
		}
	}
	t.Fatalf("symlinked file skill not discovered: %+v", cat.Sources)
}

func TestBrokenSymlinkIsSkipped(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	skillsRoot := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(skillsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "nonexistent"), filepath.Join(skillsRoot, "broken")); err != nil {
		t.Skip("symlinks unsupported")
	}
	cfg := config.Default()
	cfg.ProjectRoots = nil
	ps := NewProviderSet([]Provider{{ID: "claude-code", UserPaths: []string{"~/.claude/skills"}}})
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name == "broken" {
				t.Fatalf("broken symlink treated as skill: %+v", sk)
			}
		}
	}
}

func TestSymlinkLoopDoesNotHang(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	a := filepath.Join(home, "a")
	b := filepath.Join(home, "b")
	if err := os.MkdirAll(a, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b, filepath.Join(a, "to-b")); err != nil {
		t.Skip("symlinks unsupported")
	}
	if err := os.Symlink(a, filepath.Join(b, "to-a")); err != nil {
		t.Skip("symlinks unsupported")
	}
	// self-loop on a skills root
	if err := os.Symlink(filepath.Join(home, "loop"), filepath.Join(home, "loop")); err != nil {
		t.Skip("symlinks unsupported")
	}
	cfg := config.Default()
	cfg.ProjectRoots = nil
	// Should return, not hang.
	_ = scanSources(t, home, cfg, NewProviderSet(nil))
}

func TestSymlinkedSkillNotDoubleCounted(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	target := filepath.Join(home, "dotfiles", "gamma")
	writeSkill(t, target, "gamma")
	skillsRoot := filepath.Join(home, ".claude", "skills")
	if err := os.MkdirAll(skillsRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(skillsRoot, "gamma")); err != nil {
		t.Skip("symlinks unsupported")
	}
	cfg := config.Default()
	cfg.ProjectRoots = nil
	ps := NewProviderSet([]Provider{{ID: "claude-code", UserPaths: []string{"~/.claude/skills"}}})
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	n := 0
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name == "gamma" {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("gamma counted %d times", n)
	}
}

func TestParallelScanMatchesSerial(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	writeSkill(t, filepath.Join(home, ".claude", "skills", "alpha"), "alpha")
	writeSkill(t, filepath.Join(home, ".claude", "skills", "beta"), "beta")
	writeSkill(t, filepath.Join(home, "misc", "loose"), "loose")
	writeSkill(t, filepath.Join(home, "scratch", "skills", "teams", "release"), "release")
	writeSkill(t, filepath.Join(home, ".agents", "skills", "shared"), "shared")
	cfg := config.Default()
	cfg.ProjectRoots = nil
	ps, _, _ := LoadProviders("")
	t.Setenv("HOME", home)
	s := New(cfg, fsx.New(), ps)
	s.Home = home
	cat := s.Scan()
	var names []string
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			names = append(names, sk.Name)
		}
	}
	sort.Strings(names)
	want := "alpha,beta,loose,release,shared"
	if joinSorted(names) != want {
		t.Fatalf("got %q want %q", joinSorted(names), want)
	}
	// `shared` in ~/.agents/skills read by many agents but listed once
	n := 0
	for _, src := range cat.Sources {
		for _, sk := range src.Skills {
			if sk.Name == "shared" {
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("shared counted %d", n)
	}
}

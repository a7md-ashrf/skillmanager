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
// grouping directories are. A folder that merely contains a SKILL.md is not a
// root of its own: it belongs to some agent's private tree.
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
	want := "deploy,release"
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
	s := New(cfg, fsx.New(), NewProviderSet(nil))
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

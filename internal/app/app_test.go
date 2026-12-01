package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"skillmanager/internal/config"
	"skillmanager/internal/discover"
)

// Load must reuse the cache written by the first scan, and LoadFresh must see
// changes that happened after it.
func TestLoadUsesTheCacheUntilForced(t *testing.T) {
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	skillDir := filepath.Join(home, "deep", "wrapped", "folder", "my-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: my-skill\ndescription: does things\n---\n\n# my-skill\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.ProjectRoots = nil

	fresh, err := LoadFresh(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.Cat.Cached {
		t.Fatal("a forced scan is marked as cached")
	}
	if !hasSkill(fresh, "my-skill") {
		t.Fatalf("deeply nested skill not found: %+v", fresh.Cat.Sources)
	}

	cached, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !cached.Cat.Cached {
		t.Fatal("second load did not reuse the scan cache")
	}
	if !hasSkill(cached, "my-skill") {
		t.Fatal("cached catalog lost the skill")
	}
	if cached.Cat.Stats.Skills == 0 {
		t.Fatal("the saved catalog was cached before Finalize computed its stats")
	}

	// Removing the skill behind the program's back changes nothing until the
	// cache is bypassed: that is exactly what `r` and --refresh do.
	if err := os.RemoveAll(skillDir); err != nil {
		t.Fatal(err)
	}
	again, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Cat.Cached || !hasSkill(again, "my-skill") {
		t.Fatal("cached load rescanned instead of reusing the entry")
	}

	forced, err := LoadFresh(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if hasSkill(forced, "my-skill") {
		t.Fatal("forced rescan still lists the removed skill")
	}
}

func hasSkill(a *App, name string) bool {
	for _, sk := range a.Cat.Skills() {
		if sk.Name == name {
			return true
		}
	}
	return false
}

// The fingerprint must move for every input the scanner reads, not only the
// obvious paths. A provider's display fields and managed-directory exclusions
// belong to the snapshot too.
func TestFingerprintCoversEveryScanInput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Chdir(home)

	base := config.Default()
	base.ProjectRoots = nil
	provider := discover.Provider{ID: "p", Name: "P", Icon: "p", UserPaths: []string{"~/p/skills"}}

	fingerprintOf := func(cfg config.Config, p discover.Provider) string {
		return fingerprint(cfg, discover.NewProviderSet([]discover.Provider{p}))
	}
	baseFP := fingerprintOf(base, provider)
	seen := map[string]string{baseFP: "baseline"}
	check := func(label string, cfg config.Config, p discover.Provider) {
		t.Helper()
		fp := fingerprintOf(cfg, p)
		if other, dup := seen[fp]; dup {
			t.Fatalf("%s produced the same fingerprint as %s", label, other)
		}
		seen[fp] = label
	}

	cfg := base
	cfg.Quarantine = filepath.Join(home, "other-quarantine")
	check("quarantine", cfg, provider)

	cfg = base
	cfg.Prune = append(append([]string{}, base.Prune...), "a-new-prune-name")
	check("prune", cfg, provider)

	cfg = base
	cfg.ExtraSources = []config.ExtraSource{{Provider: "p", Scope: "user", Path: "~/extra"}}
	check("extra source", cfg, provider)

	p := provider
	p.Name = "A different name"
	check("provider name", base, p)

	p = provider
	p.WalksUp = true
	check("provider walks_up", base, p)

	p = provider
	p.AdminPaths = []string{"/etc/p/skills"}
	check("provider admin path", base, p)

	// Journal contents drive which disabled rows the snapshot carries. A
	// same-length rewrite with a preserved mtime must still invalidate it.
	journalPath := base.JournalPath()
	if err := os.MkdirAll(filepath.Dir(journalPath), 0o755); err != nil {
		t.Fatal(err)
	}
	first := []byte(`{"version":1,"entries":[]}`)
	if err := os.WriteFile(journalPath, first, 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(journalPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	withEmptyJournal := fingerprintOf(base, provider)

	second := []byte(`{"version":1,"entries":[ ]}`) // same length, different bytes
	if err := os.WriteFile(journalPath, second, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(journalPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if got := fingerprintOf(base, provider); got == withEmptyJournal {
		t.Fatal("journal content change did not invalidate the fingerprint")
	}
}

// Package app wires discovery, the journal and the toggler together. Both the
// CLI and the TUI load through here so they always see the same state.
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"skillmanager/internal/cache"
	"skillmanager/internal/catalog"
	"skillmanager/internal/config"
	"skillmanager/internal/discover"
	"skillmanager/internal/fsx"
	"skillmanager/internal/icons"
	"skillmanager/internal/journal"
	"skillmanager/internal/toggle"
	"skillmanager/internal/xdg"
)

// App is a loaded view of the machine's skills.
type App struct {
	Cfg      config.Config
	Cat      catalog.Catalog
	Journal  *journal.Store
	Toggler  *toggle.Toggler
	Icons    icons.Set
	FS       fsx.FS
	Warnings []string
}

// Load returns the machine's skills, reusing the scan cache when it is younger
// than the configured TTL.
func Load(cfg config.Config) (*App, error) { return load(cfg, false) }

// LoadFresh ignores the scan cache and walks the filesystem.
func LoadFresh(cfg config.Config) (*App, error) { return load(cfg, true) }

func load(cfg config.Config, fresh bool) (*App, error) {
	providers, warnings, err := discover.LoadProviders(xdg.ProvidersFile())
	if err != nil {
		return nil, err
	}
	f := fsx.New()
	a := &App{Cfg: cfg, FS: f, Icons: icons.New(cfg.Icons)}

	// Open the journal and reconcile crash state FIRST, so the scan-cache
	// fingerprint is computed against post-recovery journal contents.
	jr, err := journal.Open(cfg.JournalPath())
	if err != nil {
		return nil, err
	}
	a.Journal = jr
	a.Toggler = toggle.New(f, jr, cfg.QuarantineRoot())
	// Crash reconciliation before presenting anything: unambiguous states are
	// auto-repaired, ambiguous ones are marked damaged, nothing is deleted.
	var recoverWarnings []string
	if err := jr.ResolveLegacyStorePaths(f, cfg.QuarantineRoot()); err != nil {
		recoverWarnings = append(recoverWarnings, "journal recovery: could not normalize quarantine paths: "+err.Error())
	}
	if notes, err := jr.Recover(f); err == nil {
		for _, n := range notes {
			recoverWarnings = append(recoverWarnings, "journal recovery: "+n.Skill+": "+n.Action+" ("+n.Detail+")")
		}
	}

	// fingerprint AFTER recovery; cache.Load and cache.Save use the same key.
	fp := fingerprint(cfg, providers)
	if !fresh {
		if cat, ok := cache.Load(fp, cfg.CacheDuration(), time.Now()); ok {
			a.Cat = cat
		}
	}
	// Home is set by every scan and empty in a zero catalog, so it doubles as
	// "no usable cache".
	scanned := false
	if a.Cat.Home == "" {
		a.Cat = discover.New(cfg, f, providers).Scan()
		a.Cat.Cached = false
		scanned = true
	}
	a.Cat.Warnings = mergeWarnings(warnings, a.Cat.Warnings, recoverWarnings)
	a.Warnings = a.Cat.Warnings

	a.Cat.Finalize(jr.All())
	// Save only a finalized catalog: its stats and disabled rows are part of
	// the snapshot the next run expects.
	if scanned {
		_ = cache.Save(fp, a.Cat)
	}
	return a, nil
}

// Reload walks the filesystem again, ignoring the cache, and stores the result
// for the next run. The TUI's `r` and the CLI's --refresh go through here.
func (a *App) Reload() error {
	providers, warnings, err := discover.LoadProviders(xdg.ProvidersFile())
	if err != nil {
		return err
	}
	a.Cat = discover.New(a.Cfg, a.FS, providers).Scan()
	a.Cat.Cached = false
	a.Cat.Warnings = mergeWarnings(warnings, a.Cat.Warnings)
	a.Warnings = a.Cat.Warnings
	// Recover first, then fingerprint post-recovery, then Finalize + save.
	if err := a.Journal.ResolveLegacyStorePaths(a.FS, a.Cfg.QuarantineRoot()); err != nil {
		a.Cat.Warnings = append(a.Cat.Warnings, "journal recovery: could not normalize quarantine paths: "+err.Error())
	}
	if notes, err := a.Journal.Recover(a.FS); err == nil {
		for _, n := range notes {
			a.Cat.Warnings = append(a.Cat.Warnings, "journal recovery: "+n.Skill+": "+n.Action+" ("+n.Detail+")")
		}
		a.Warnings = a.Cat.Warnings
	}
	a.Cat.Finalize(a.Journal.All())
	_ = cache.Save(fingerprint(a.Cfg, providers), a.Cat)
	return nil
}

// fingerprint hashes everything that changes what a scan would find: the paths
// and depths, the provider table, the working directory (a project root source),
// the program's own excluded directories and the journal, whose contents decide
// which disabled rows Finalize attaches.
func fingerprint(cfg config.Config, ps *discover.ProviderSet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "v2\nhome=%s\n", xdg.Home())
	if cwd, err := os.Getwd(); err == nil {
		fmt.Fprintf(&b, "cwd=%s\n", cwd)
	}
	fmt.Fprintf(&b, "xdg=%s|%s|%s\n", xdg.ConfigDir(), xdg.StateDir(), xdg.CacheDir())
	fmt.Fprintf(&b, "quarantine=%s\n", cfg.QuarantineRoot())
	// Discovery directory mtimes catch new sibling sources not in SourceSig.
	var roots []string
	addRoot := func(p string) {
		if p == "" {
			return
		}
		p = xdg.Expand(p)
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		roots = append(roots, filepath.Clean(p))
	}
	for _, root := range cfg.ResolvedProjectRoots() {
		addRoot(root)
	}
	for _, es := range cfg.ExtraSources {
		addRoot(es.Path)
		addRoot(filepath.Dir(es.Path))
	}
	for _, p := range ps.List() {
		for _, root := range p.UserPaths {
			addRoot(root)
		}
		for _, root := range p.AdminPaths {
			addRoot(root)
		}
	}
	sort.Strings(roots)
	last := ""
	for _, root := range roots {
		if root == last {
			continue
		}
		last = root
		fmt.Fprintf(&b, "root=%s\n", cache.PathSig(root))
	}
	fmt.Fprintf(&b, "depths=%d/%d/%d\n", cfg.HomeScanDepth, cfg.ProjectScanDepth, cfg.ProjectSearchDepth)
	fmt.Fprintf(&b, "roots=%s\nprune=%s\n", strings.Join(cfg.ProjectRoots, ","), strings.Join(cfg.Prune, ","))
	for _, es := range cfg.ExtraSources {
		fmt.Fprintf(&b, "extra=%s|%s|%s\n", es.Provider, es.Scope, es.Path)
	}
	for _, p := range ps.List() {
		fmt.Fprintf(&b, "p=%s|%s|%s|%s|%s|%s|%s|%s|%s\n",
			p.ID,
			p.Name,
			p.Icon,
			p.Homepage,
			strings.Join(p.UserPaths, ","),
			strings.Join(p.ProjectPaths, ","),
			strings.Join(p.AdminPaths, ","),
			strings.Join(p.ManagedPaths, ","),
			strings.Join(p.Compat, ","),
		)
	}
	// Hash the contents, not size+mtime: a rewrite with the same length and a
	// preserved timestamp must still invalidate the snapshot.
	if data, err := os.ReadFile(cfg.JournalPath()); err == nil {
		fmt.Fprintf(&b, "journal=%s\n", fsx.ShortHash(string(data)))
	}
	return fsx.ShortHash(b.String())
}

// mergeWarnings joins warning lists without repeating a line, so the provider
// warnings a cached catalog already carries are not printed twice.
func mergeWarnings(lists ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, list := range lists {
		for _, w := range list {
			if seen[w] {
				continue
			}
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

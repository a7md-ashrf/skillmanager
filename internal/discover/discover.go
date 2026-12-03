package discover

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"skillmanager/internal/catalog"
	"skillmanager/internal/config"
	"skillmanager/internal/detect"
	"skillmanager/internal/fsx"
	"skillmanager/internal/skill"
	"skillmanager/internal/xdg"
)

// Scanner turns the provider table and the filesystem into a catalog.
type Scanner struct {
	Home      string
	Fs        fsx.FS
	Cfg       config.Config
	Providers *ProviderSet

	warnMu   sync.Mutex
	warnings []string
}

func (s *Scanner) warn(msg string) {
	s.warnMu.Lock()
	s.warnings = append(s.warnings, msg)
	s.warnMu.Unlock()
}

// scanParallel scans each candidate source concurrently (Phase A), preserving
// input order in the output. Expensive per-source work (scanDir, TreeSize,
// ReadFile, ParseFrontmatter) runs in parallel; shared state is not touched
// here (warnings are mutex-guarded; `claimed` merging happens serially).
func (s *Scanner) scanParallel(srcs []catalog.Source) []catalog.Source {
	out := make([]catalog.Source, len(srcs))
	if len(srcs) == 0 {
		return out
	}
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}
	if workers > 8 {
		workers = 8
	}
	if workers > len(srcs) {
		workers = len(srcs)
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i := range srcs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			src := srcs[i]
			src.Skills, src.Err = s.scanDir(src)
			out[i] = src
		}(i)
	}
	wg.Wait()
	return out
}

// New builds a scanner for the given configuration.
func New(cfg config.Config, f fsx.FS, ps *ProviderSet) *Scanner {
	return &Scanner{Home: xdg.Home(), Fs: f, Cfg: cfg, Providers: ps}
}

// claims tracks which directories have already been turned into sources.
// Identity is by path *and* by inode, because the same directory is reachable
// through differently-cased or symlinked paths.
type claims struct {
	paths map[string]bool
	infos []os.FileInfo
}

func newClaims() *claims { return &claims{paths: map[string]bool{}} }

func (c *claims) has(path string, fi os.FileInfo) bool {
	if c.paths[path] {
		return true
	}
	for _, existing := range c.infos {
		if os.SameFile(existing, fi) {
			return true
		}
	}
	return false
}

func (c *claims) add(path string, fi os.FileInfo) {
	c.paths[path] = true
	if fi != nil {
		c.infos = append(c.infos, fi)
	}
}

// ownsFile reports whether fi is one of the claimed directories. Identity is by
// inode, so a case-insensitive or symlinked alias of a claimed directory is not
// walked into twice.
func (c *claims) ownsFile(fi os.FileInfo) bool {
	return sameAsAny(fi, c.infos)
}

// sameAsAny compares by inode rather than by path string.
func sameAsAny(fi os.FileInfo, list []os.FileInfo) bool {
	if fi == nil {
		return false
	}
	for _, other := range list {
		if other != nil && os.SameFile(fi, other) {
			return true
		}
	}
	return false
}

// covers reports whether path is a claimed directory or lives inside one, so a
// deep walk does not rediscover the skills a provider already owns.
func (c *claims) covers(path string) bool {
	path = filepath.Clean(path)
	for p := range c.paths {
		if path == p || strings.HasPrefix(path, p+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// Scan discovers every source and skill it can find.
func (s *Scanner) Scan() catalog.Catalog {
	start := time.Now()
	cat := catalog.Catalog{Home: s.Home, ScannedAt: start}
	claimed := newClaims()
	var queued []catalog.Source

	add := func(scope skill.Scope, providerID, path, project string, agents []string) {
		path = filepath.Clean(path)
		if path == "" {
			return
		}
		fi, err := s.Fs.Stat(path)
		if err != nil || !fi.IsDir() || claimed.has(path, fi) {
			return
		}
		if len(agents) == 0 {
			agents = []string{providerID}
		}
		claimed.add(path, fi)
		name := providerID
		icon := "skill"
		if p, ok := s.Providers.Find(providerID); ok {
			if p.Name != "" {
				name = p.Name
			}
			if p.Icon != "" {
				icon = p.Icon
			}
		}
		src := catalog.Source{
			Key:          skill.SourceKey(scope, path),
			Provider:     providerID,
			ProviderName: name,
			Scope:        scope,
			Path:         path,
			Display:      xdg.Collapse(s.Home, path),
			Agents:       agents,
			Project:      project,
			Icon:         icon,
			ReadOnly:     s.isReadOnly(path),
		}
		// Queue for Phase A (parallel scan); Phase B merges serially to keep
		// `claimed` order + output deterministic.
		queued = append(queued, src)
	}

	for _, p := range s.Providers.List() {
		for _, up := range p.UserPaths {
			add(skill.ScopeUser, p.ID, xdg.Expand(up), "", s.Providers.UserPathAgents(xdg.Expand(up)))
		}
		for _, ap := range p.AdminPaths {
			add(skill.ScopeAdmin, p.ID, xdg.Expand(ap), "", s.Providers.AdminPathAgents(xdg.Expand(ap)))
		}
	}

	for _, es := range s.Cfg.ExtraSources {
		scope := parseScope(es.Scope)
		path := xdg.Expand(es.Path)
		add(scope, es.Provider, path, "", s.Providers.UserPathAgents(path))
	}

	roots := s.projectRoots()
	for _, root := range roots {
		cat.Projects = append(cat.Projects, s.projectInfo(root))
		for _, dir := range s.projectDirs(root) {
			for _, p := range s.Providers.List() {
				for _, rel := range p.ProjectPaths {
					cand := filepath.Join(dir, filepath.FromSlash(rel))
					agents := s.Providers.ProjectPathAgents(rel)
					add(skill.ScopeProject, p.ID, cand, root, agents)
				}
			}
		}
	}

	// Phase B (serial): merge scanned sources in deterministic order.
	for _, src := range s.scanParallel(queued) {
		if src.Err != "" {
			s.warn(src.Display + ": " + src.Err)
		}
		for _, sk := range src.Skills {
			if !sk.Symlink {
				continue
			}
			if tfi, err := s.Fs.Stat(sk.ItemPath()); err == nil {
				if tgt, err := filepath.EvalSymlinks(sk.ItemPath()); err == nil {
					claimed.add(filepath.Clean(tgt), tfi)
				} else {
					claimed.add(filepath.Clean(sk.ItemPath()), tfi)
				}
			}
		}
		cat.Sources = append(cat.Sources, src)
	}

	if s.Cfg.HomeScanDepth != 0 {
		for _, src := range s.unclaimed(claimed, roots) {
			cat.Sources = append(cat.Sources, src)
		}
	}

	cat.Warnings = append(cat.Warnings, s.warnings...)
	cat.DurationMS = time.Since(start).Milliseconds()
	return cat
}

// ProjectRoots exposes the detected project roots (used by tests and doctor).
func (s *Scanner) ProjectRoots() []string { return s.projectRoots() }

func (s *Scanner) projectRoots() []string {
	seen := map[string]bool{}
	var infos []os.FileInfo
	var out []string
	add := func(p string) {
		p = filepath.Clean(p)
		fi, err := s.Fs.Stat(p)
		if err != nil || !fi.IsDir() || seen[p] {
			return
		}
		for _, existing := range infos {
			if os.SameFile(existing, fi) {
				return
			}
		}
		seen[p] = true
		infos = append(infos, fi)
		out = append(out, p)
	}
	for _, container := range s.Cfg.ResolvedProjectRoots() {
		if s.looksLikeProject(container) {
			add(container)
			continue
		}
		s.walkProjects(container, 1, add)
	}
	if cwd, err := os.Getwd(); err == nil {
		if root, ok := s.gitRoot(cwd); ok {
			add(root)
		}
	}
	sort.Strings(out)
	return out
}

// walkProjects descends through container directories (client/app/repo) looking
// for project roots, so a repository wrapped in extra folders is still found.
// It stops at a project: the project pass scans everything inside it.
func (s *Scanner) walkProjects(dir string, depth int, add func(string)) {
	if limit := s.Cfg.ProjectSearchDepth; limit >= 0 && depth > limit {
		return
	}
	entries, err := s.Fs.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || s.Cfg.IsPruned(e.Name()) {
			continue
		}
		child := filepath.Join(dir, e.Name())
		if fi, err := s.Fs.Lstat(child); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if s.looksLikeProject(child) {
			add(child)
			continue
		}
		s.walkProjects(child, depth+1, add)
	}
}

func (s *Scanner) looksLikeProject(dir string) bool {
	if fsx.Exists(s.Fs, filepath.Join(dir, ".git")) {
		return true
	}
	return detect.LooksLikeProject(s.Fs, dir)
}

// gitRoot walks up from dir until it finds a .git entry.
func (s *Scanner) gitRoot(dir string) (string, bool) {
	dir = filepath.Clean(dir)
	for {
		if fsx.Exists(s.Fs, filepath.Join(dir, ".git")) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// projectDirs returns the project root plus subdirectories down to the
// configured depth, so monorepo packages contribute their own skills.
func (s *Scanner) projectDirs(root string) []string {
	out := []string{root}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > s.Cfg.ProjectScanDepth {
			return
		}
		entries, err := s.Fs.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, ".") || s.Cfg.IsPruned(name) {
				continue
			}
			child := filepath.Join(dir, name)
			if fi, err := s.Fs.Lstat(child); err != nil || fi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			out = append(out, child)
			walk(child, depth+1)
		}
	}
	walk(root, 1)
	return out
}

func (s *Scanner) projectInfo(root string) catalog.Project {
	info := detect.Detect(s.Fs, root)
	return catalog.Project{
		Root:      root,
		Name:      filepath.Base(root),
		Display:   xdg.Collapse(s.Home, root),
		Language:  info.Language,
		Framework: info.Framework,
		Icon:      info.Icon,
		Badges:    info.Badges,
	}
}

// unclaimed walks the whole user scope for skill roots that no provider claims,
// so a stray skills/ folder is visible instead of silently ignored. Two shapes
// are roots: a directory named skills/skill (scanned as a grouping root), and
// any directory containing its own SKILL.md, which becomes a one-skill source
// wherever it lives. Agent-managed subtrees (providers' managed_paths) and
// provider-claimed sources are never exposed as user-managed rows.
func (s *Scanner) unclaimed(claimed *claims, projectRoots []string) []catalog.Source {
	// Anything the program owns itself must never come back as a new user
	// skill: the quarantine holds disabled skills, and project roots belong to
	// the project pass.
	excluded := []string{xdg.StateDir(), s.Cfg.QuarantineRoot(), xdg.ConfigDir()}
	set := append(append([]string{}, excluded...), projectRoots...)
	skip := func(p string) bool {
		for _, root := range set {
			if root == "" {
				continue
			}
			if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
				return true
			}
		}
		return claimed.covers(p)
	}
	// The same exclusions by inode: on a case-insensitive filesystem
	// ~/Projects and ~/projects are one directory with two spellings, and a
	// string prefix test would walk it twice.
	var stop []os.FileInfo
	for _, root := range set {
		if root == "" {
			continue
		}
		if fi, err := s.Fs.Stat(root); err == nil {
			stop = append(stop, fi)
		}
	}

	limit := s.Cfg.HomeScanDepth
	var out []catalog.Source
	var visited []os.FileInfo // inodes already walked: symlink loops cannot hang
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if limit >= 0 && depth > limit {
			return
		}
		entries, err := s.Fs.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if s.Cfg.IsPruned(name) {
				continue
			}
			child := filepath.Join(dir, name)
			if skip(child) {
				continue
			}
			if s.Providers != nil && s.Providers.IsManagedPath(child) {
				continue
			}
			fi, err := s.Fs.Lstat(child)
			if err != nil {
				continue
			}
			// A symlink to a directory is walked once (inode dedup) and can
			// itself be a skills root or a standalone skill; symlinked
			// grouping trees are not descended blindly. Broken links are
			// skipped.
			symlink := fi.Mode()&os.ModeSymlink != 0
			target, terr := s.Fs.Stat(child)
			if symlink && terr != nil {
				s.warn(child + ": broken symlink skipped")
				continue
			}
			isDir := fi.IsDir() || (symlink && terr == nil && target.IsDir())
			if !isDir {
				continue
			}
			if sameAsAny(fi, stop) || sameAsAny(target, stop) || claimed.ownsFile(fi) || claimed.ownsFile(target) {
				continue
			}
			if sameAsAny(fi, visited) || sameAsAny(target, visited) {
				continue
			}
			visited = append(visited, fi, target)
			if lower := strings.ToLower(name); lower == "skills" || lower == "skill" {
				if src, ok := s.unclaimedSource(child); ok {
					claimed.add(child, target)
					out = append(out, src)
				}
				continue
			}
			// A standalone skill folder anywhere under home is a one-skill
			// source; do not descend into it (its scripts are not skills).
			if fsx.Exists(s.Fs, filepath.Join(child, "SKILL.md")) {
				if src, ok := s.standaloneSource(child); ok {
					claimed.add(child, target)
					out = append(out, src)
				}
				continue
			}
			if symlink {
				// Do not blindly descend through symlinked grouping trees.
				continue
			}
			walk(child, depth+1)
		}
	}
	walk(s.Home, 0)
	return out
}

// unclaimedSource wraps a directory of skills that no provider claims.
func (s *Scanner) unclaimedSource(path string) (catalog.Source, bool) {
	src := s.newUnclaimedSource(path)
	src.Skills, src.Err = s.scanDir(src)
	if len(src.Skills) == 0 {
		return catalog.Source{}, false
	}
	return src, true
}

// standaloneSource builds a one-skill source for a directory containing its
// own SKILL.md, anywhere under home.
func (s *Scanner) standaloneSource(path string) (catalog.Source, bool) {
	entry := filepath.Join(path, "SKILL.md")
	if !fsx.Exists(s.Fs, entry) {
		return catalog.Source{}, false
	}
	src := s.newUnclaimedSource(path)
	src.Skills = []skill.Skill{s.buildSkill(entry, path, false, src)}
	return src, true
}

func (s *Scanner) newUnclaimedSource(path string) catalog.Source {
	return catalog.Source{
		Key:          skill.SourceKey(skill.ScopeUser, path),
		Provider:     "unclaimed",
		ProviderName: "unclaimed",
		Scope:        skill.ScopeUser,
		Path:         path,
		Display:      xdg.Collapse(s.Home, path),
		Unclaimed:    true,
		Icon:         "unclaimed",
		ReadOnly:     s.isReadOnly(path),
	}
}

// scanDir reads one source directory: bare <name>.md files at the root, plus
// directory-form skills (a SKILL.md at any depth inside a grouping directory).
func (s *Scanner) scanDir(src catalog.Source) ([]skill.Skill, string) {
	entries, err := s.Fs.ReadDir(src.Path)
	if err != nil {
		return nil, err.Error()
	}
	var out []skill.Skill
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(src.Path, name)
		if s.entryIsDir(path, e) {
			continue
		}
		if !strings.EqualFold(filepath.Ext(name), ".md") {
			continue
		}
		// A SKILL.md at the root of a source describes the source itself, not
		// a bare skill named "SKILL".
		if strings.EqualFold(name, "SKILL.md") {
			continue
		}
		// A broken symlink is not a working skill.
		if e.Type()&os.ModeSymlink != 0 {
			if _, err := s.Fs.Stat(path); err != nil {
				s.warn(path + ": broken symlink skipped")
				continue
			}
		}
		out = append(out, s.buildSkill(path, src.Path, true, src))
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sub := filepath.Join(src.Path, e.Name())
		if !s.entryIsDir(sub, e) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			// A symlinked directory-form skill: manage the link, not its
			// target. Do not descend through symlinked grouping directories.
			if fsx.Exists(s.Fs, filepath.Join(sub, "SKILL.md")) {
				out = append(out, s.buildSkill(filepath.Join(sub, "SKILL.md"), sub, false, src))
			} else {
				s.warn(sub + ": broken symlink skipped")
			}
			continue
		}
		if fsx.Exists(s.Fs, filepath.Join(sub, "SKILL.md")) {
			out = append(out, s.buildSkill(filepath.Join(sub, "SKILL.md"), sub, false, src))
			continue
		}
		s.collectGrouped(sub, 3, src, &out)
	}
	return out, ""
}

// entryIsDir reports whether e is a directory, resolving symlinks. A broken
// symlink is not a directory.
func (s *Scanner) entryIsDir(path string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink != 0 {
		if fi, err := s.Fs.Stat(path); err == nil {
			return fi.IsDir()
		}
	}
	return false
}

// collectGrouped finds SKILL.md files in grouping directories such as
// skills/teams/release/SKILL.md, without descending into a skill itself.
func (s *Scanner) collectGrouped(dir string, depth int, src catalog.Source, out *[]skill.Skill) {
	if depth <= 0 {
		return
	}
	entries, err := s.Fs.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if fsx.Exists(s.Fs, filepath.Join(sub, "SKILL.md")) {
			*out = append(*out, s.buildSkill(filepath.Join(sub, "SKILL.md"), sub, false, src))
			continue
		}
		s.collectGrouped(sub, depth-1, src, out)
	}
}

func (s *Scanner) buildSkill(entryPath, dir string, isFile bool, src catalog.Source) skill.Skill {
	sk := skill.Skill{
		Dir:       dir,
		Entry:     entryPath,
		SourceKey: src.Key,
		Provider:  src.Provider,
		Scope:     src.Scope,
		Project:   src.Project,
		Enabled:   true,
		IsFile:    isFile,
	}
	fallback := filepath.Base(dir)
	if isFile {
		fallback = strings.TrimSuffix(filepath.Base(entryPath), filepath.Ext(entryPath))
	}
	sk.Name = fallback

	item := sk.ItemPath()
	// Record a symlinked item: the toggle manages the link, never its target.
	if lfi, err := s.Fs.Lstat(item); err == nil && lfi.Mode()&os.ModeSymlink != 0 {
		sk.Symlink = true
	}
	if fi, err := s.Fs.Stat(item); err == nil {
		sk.ModTime = fi.ModTime()
	}
	if files, bytes, err := fsx.TreeSize(s.Fs, item); err == nil {
		sk.Files, sk.Bytes = files, bytes
	}

	data, err := s.Fs.ReadFile(entryPath)
	if err != nil {
		sk.Warnings = append(sk.Warnings, "unreadable: "+err.Error())
		return sk
	}
	fm, _, err := skill.ParseFrontmatter(data)
	if err != nil {
		sk.Warnings = append(sk.Warnings, err.Error())
	}
	if strings.TrimSpace(fm.Name) != "" {
		sk.Name = strings.TrimSpace(fm.Name)
	} else {
		sk.Warnings = append(sk.Warnings, "missing name in frontmatter")
	}
	sk.Description = strings.TrimSpace(fm.Description)
	if sk.Description == "" {
		sk.Warnings = append(sk.Warnings, "missing description in frontmatter")
	}
	return sk
}

func (s *Scanner) isReadOnly(path string) bool {
	// read-only if not actually writable OR owner-write bit clear
	if !s.Fs.Writable(path) {
		return true
	}
	if fi, err := s.Fs.Stat(path); err == nil && fi.Mode().Perm()&0o200 == 0 {
		return true
	}
	return false
}

func parseScope(s string) skill.Scope {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "project":
		return skill.ScopeProject
	case "admin":
		return skill.ScopeAdmin
	default:
		return skill.ScopeUser
	}
}

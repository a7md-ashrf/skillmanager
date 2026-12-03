// Package cache stores the last scan so a run does not have to walk the whole
// home directory again. It is a speed-up only: an entry is reused only while it
// is younger than the configured TTL and was produced from the same fingerprint
// of everything that changes what a scan would find.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"skillmanager/internal/catalog"
	"skillmanager/internal/fsx"
	"skillmanager/internal/xdg"
)

// version is bumped whenever the cached shape changes, which invalidates every
// older file without any migration.
const version = 2 // bumped: added source_sig invalidation

type entry struct {
	Version     int             `json:"version"`
	Fingerprint string          `json:"fingerprint"`
	SourceSig   string          `json:"source_sig"`
	ScannedAt   time.Time       `json:"scanned_at"`
	Catalog     catalog.Catalog `json:"catalog"`
}

// Path is the cache file.
func Path() string { return filepath.Join(xdg.CacheDir(), "scan.json") }

// Load returns the cached catalog when it is younger than ttl and was written
// for the same fingerprint.
func Load(fp string, ttl time.Duration, now time.Time) (catalog.Catalog, bool) {
	if ttl <= 0 {
		return catalog.Catalog{}, false
	}
	data, err := os.ReadFile(Path())
	if err != nil {
		return catalog.Catalog{}, false
	}
	var e entry
	if err := json.Unmarshal(data, &e); err != nil {
		return catalog.Catalog{}, false
	}
	if e.Version != version || e.Fingerprint != fp || e.Catalog.Home == "" {
		return catalog.Catalog{}, false
	}
	// Freshness without a full rescan: if the known source roots (and their
	// SKILL.md) haven't changed (mtime+size) and no source was added/removed,
	// the cached snapshot is still valid. In-place SKILL.md edits bump mtime.
	if e.SourceSig != "" && e.SourceSig != SourceSig(e.Catalog.Sources) {
		return catalog.Catalog{}, false
	}
	age := now.Sub(e.ScannedAt)
	// A clock that went backwards must not keep an entry alive forever.
	if age < 0 || age > ttl {
		return catalog.Catalog{}, false
	}
	cat := e.Catalog
	cat.ScannedAt = e.ScannedAt
	cat.Cached = true
	return cat, true
}

// Save writes cat for the next run. A failure here is never fatal: the scan
// itself already succeeded.
func Save(fp string, cat catalog.Catalog) error {
	cat.Cached = false
	data, err := json.Marshal(entry{
		Version:     version,
		Fingerprint: fp,
		SourceSig:   SourceSig(cat.Sources),
		ScannedAt:   cat.ScannedAt,
		Catalog:     cat,
	})
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(Path(), data, 0o644)
}

// Clear removes the cache, so the next run must scan again.
func Clear() error {
	err := os.Remove(Path())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// PathSig returns a cheap mtime+size signature for one path. Missing paths are
// encoded distinctly so adding a directory changes the value.
func PathSig(p string) string { return sigPath(p) }

// SourceSig fingerprints the known source roots cheaply (stat, not read):
// path + mtime + size for each source, its parent, and its SKILL.md. A
// hand-added or removed skill in a known source changes a directory mtime; an
// in-place SKILL.md edit changes its mtime. A new sibling source under a known
// parent also invalidates. Sorted + hashed for a stable value.
func SourceSig(srcs []catalog.Source) string {
	var parts []string
	for _, s := range srcs {
		parts = append(parts, sigPath(s.Path))
		parts = append(parts, sigPath(filepath.Dir(s.Path)))
		parts = append(parts, sigPath(filepath.Join(s.Path, "SKILL.md")))
		for _, sk := range s.Skills {
			parts = append(parts, sigPath(sk.Entry))
			parts = append(parts, sigPath(filepath.Dir(sk.Entry)))
			if sk.IsFile {
				parts = append(parts, sigPath(sk.Dir))
			} else {
				parts = append(parts, sigPath(sk.Dir))
				parts = append(parts, sigPath(filepath.Dir(sk.Dir)))
				parts = append(parts, sigPath(sk.ItemPath()))
				parts = append(parts, sigPath(filepath.Dir(sk.ItemPath())))
			}
		}
	}
	sort.Strings(parts)
	h := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(h[:])
}

func sigPath(p string) string {
	fi, err := os.Lstat(p)
	if err != nil {
		return p + "|?"
	}
	return fmt.Sprintf("%s|%d|%d", p, fi.ModTime().UnixNano(), fi.Size())
}

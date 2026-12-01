// Package cache stores the last scan so a run does not have to walk the whole
// home directory again. It is a speed-up only: an entry is reused only while it
// is younger than the configured TTL and was produced from the same fingerprint
// of everything that changes what a scan would find.
package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"skillmanager/internal/catalog"
	"skillmanager/internal/fsx"
	"skillmanager/internal/xdg"
)

// version is bumped whenever the cached shape changes, which invalidates every
// older file without any migration.
const version = 1

type entry struct {
	Version     int             `json:"version"`
	Fingerprint string          `json:"fingerprint"`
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

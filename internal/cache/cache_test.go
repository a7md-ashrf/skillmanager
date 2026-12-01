package cache

import (
	"testing"
	"time"

	"skillmanager/internal/catalog"
)

func TestLoadOnlyReusesFreshMatchingScans(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	now := time.Now()
	cat := catalog.Catalog{Home: "/home/me", ScannedAt: now, DurationMS: 12}
	cat.Stats.Skills = 3

	if err := Save("fp-1", cat); err != nil {
		t.Fatal(err)
	}

	got, ok := Load("fp-1", 9*time.Hour, now.Add(time.Hour))
	if !ok {
		t.Fatal("expected the cache to be reused inside its TTL")
	}
	if !got.Cached {
		t.Fatal("a cache hit must be marked as cached")
	}
	if got.Home != "/home/me" || got.Stats.Skills != 3 {
		t.Fatalf("cached catalog lost data: %+v", got)
	}

	if _, ok := Load("fp-2", 9*time.Hour, now.Add(time.Hour)); ok {
		t.Fatal("a different fingerprint must miss")
	}
	if _, ok := Load("fp-1", 9*time.Hour, now.Add(10*time.Hour)); ok {
		t.Fatal("an entry older than the TTL must miss")
	}
	if _, ok := Load("fp-1", 0, now); ok {
		t.Fatal("ttl 0 must disable the cache")
	}
}

func TestClearForcesTheNextScan(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	cat := catalog.Catalog{Home: "/home/me", ScannedAt: time.Now()}
	if err := Save("fp", cat); err != nil {
		t.Fatal(err)
	}
	if err := Clear(); err != nil {
		t.Fatal(err)
	}
	if _, ok := Load("fp", 9*time.Hour, time.Now()); ok {
		t.Fatal("cleared cache still hit")
	}
}

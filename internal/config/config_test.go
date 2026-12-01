package config

import (
	"testing"
	"time"
)

func TestCacheDurationIsNineHoursAndForgeable(t *testing.T) {
	if got := Default().CacheDuration(); got != 9*time.Hour {
		t.Fatalf("default cache ttl = %s, want 9h", got)
	}
	if got := (Config{CacheTTL: "30m"}).CacheDuration(); got != 30*time.Minute {
		t.Fatalf("parsed ttl = %s, want 30m", got)
	}
	if got := (Config{CacheTTL: "0"}).CacheDuration(); got != 0 {
		t.Fatalf("ttl 0 = %s, want 0 (cache disabled)", got)
	}
	if got := (Config{CacheTTL: "not a duration"}).CacheDuration(); got != DefaultCacheTTL {
		t.Fatalf("bad ttl = %s, want the default", got)
	}
}

// The reported bug: only a few levels were searched, so wrapped folders were
// missed. The defaults must now walk the whole scope.
func TestDefaultsSearchTheWholeUserScope(t *testing.T) {
	d := Default()
	if d.HomeScanDepth >= 0 {
		t.Fatalf("home_scan_depth = %d, want unlimited (negative)", d.HomeScanDepth)
	}
	if d.ProjectSearchDepth < 2 {
		t.Fatalf("project_search_depth = %d, want nested projects found", d.ProjectSearchDepth)
	}
}

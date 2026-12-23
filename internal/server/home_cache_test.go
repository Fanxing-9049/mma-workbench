package server

import (
	"testing"
	"time"
)

func TestHomeCacheSetGetClear(t *testing.T) {
	var c homeCache
	if c.Latest() != nil || c.Lib("x") != nil || c.Mdc() != nil {
		t.Fatal("zero value should be empty")
	}
	c.SetLatest(&homeLatestCache{ts: 1})
	c.SetLib("x", &homeLibCache{t: time.Now()})
	c.SetMdc(&homeMdcCache{at: time.Now()})
	if c.Latest() == nil || c.Lib("x") == nil || c.Mdc() == nil {
		t.Fatal("values not stored")
	}
	c.Clear()
	if c.Latest() != nil || c.Lib("x") != nil {
		t.Fatal("clear did not drop latest/lib")
	}
	if c.Mdc() == nil {
		t.Fatal("clear should keep mdc cache")
	}
	c.SetLib("y", &homeLibCache{t: time.Now()})
	if c.Lib("y") == nil {
		t.Fatal("set after clear failed")
	}
}

func TestHomeRowsCacheRoundTrip(t *testing.T) {
	var c homeCache
	if v := c.Rows("latest|18|*|1"); v != nil {
		t.Fatal("empty cache must miss")
	}
	c.SetRows("latest|18|*|1", map[string]any{"items": []any{}, "total": 0})
	if got := c.Rows("latest|18|*|1"); got == nil || got["total"] != 0 {
		t.Fatalf("cache hit failed: %#v", got)
	}
	c.Clear()
	if got := c.Rows("latest|18|*|1"); got != nil {
		t.Fatal("Clear must drop rows")
	}
}

func TestCacheGenerationBumpsOnCatalogAndHomeInvalidation(t *testing.T) {
	s := &Server{}
	if s.cacheGeneration() != 0 {
		t.Fatal("fresh server generation should be 0")
	}
	s.bumpCacheGeneration()
	s.homeCachesClear()
	if got := s.cacheGeneration(); got != 2 {
		t.Fatalf("generation = %d, want 2", got)
	}
}

func TestAllowedLibFingerprintDistinguishesNilEmptyAndSets(t *testing.T) {
	if allowedLibFingerprint(nil) != "*" {
		t.Fatal("nil should mean all libraries")
	}
	if allowedLibFingerprint(map[string]bool{}) != "!" {
		t.Fatal("empty map should mean no libraries")
	}
	a := allowedLibFingerprint(map[string]bool{"库A": true, "库B": true})
	b := allowedLibFingerprint(map[string]bool{"库B": true, "库A": true})
	if a != b || a == "*" || a == "!" {
		t.Fatalf("set fingerprint not deterministic: %q %q", a, b)
	}
	if a == allowedLibFingerprint(map[string]bool{"库A": true}) {
		t.Fatal("different sets must have different fingerprints")
	}
}

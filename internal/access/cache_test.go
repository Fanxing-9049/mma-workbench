package access

import (
	"testing"
	"time"
)

func TestStrmIndexCache(t *testing.T) {
	var c StrmIndexCache
	now := time.Now()
	if _, ok := c.Get(now); ok {
		t.Fatal("empty cache should miss")
	}
	c.Set(map[string]string{"http://a": "L"}, now)
	if m, ok := c.Get(now.Add(10 * time.Second)); !ok || m["http://a"] != "L" {
		t.Fatal("fresh cache should hit")
	}
	if _, ok := c.Get(now.Add(2 * time.Minute)); ok {
		t.Fatal("stale cache should miss")
	}
	if !c.BeginBackfill() {
		t.Fatal("first backfill should claim slot")
	}
	if c.BeginBackfill() {
		t.Fatal("second backfill should be refused")
	}
	c.EndBackfill()
	if !c.BeginBackfill() {
		t.Fatal("backfill flag not released")
	}
	c.EndBackfill()
	c.Invalidate()
	if _, ok := c.Get(now); ok {
		t.Fatal("invalidate failed")
	}
}

func TestFolderStrmCacheAllowed(t *testing.T) {
	var c FolderStrmCache
	builds := 0
	build := func() map[string]bool {
		builds++
		return map[string]bool{"http://a": true}
	}
	if !c.Allowed("http://a", build) || c.Allowed("http://b", build) {
		t.Fatal("wrong membership")
	}
	if builds != 1 {
		t.Fatalf("builds = %d", builds)
	}
}

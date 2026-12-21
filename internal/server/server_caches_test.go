package server

import (
	"testing"
	"time"

	"mma/internal/mdc"
)

func TestOverviewCacheGetSetInvalidate(t *testing.T) {
	var c overviewCache
	if _, ok := c.Get(false); ok {
		t.Fatal("expected miss")
	}
	c.Set(map[string]any{"total": 1})
	if v, ok := c.Get(false); !ok || v["total"] != 1 {
		t.Fatalf("get = %v %v", v, ok)
	}
	if _, ok := c.Get(true); ok {
		t.Fatal("force should bypass")
	}
	c.Invalidate()
	if _, ok := c.Get(false); ok {
		t.Fatal("invalidate failed")
	}
}

func TestMdcDirsCache(t *testing.T) {
	var c mdcDirsCache
	if _, ok := c.Get(); ok {
		t.Fatal("expected miss")
	}
	c.Set(map[string][]any{"/a": {1, "X"}})
	if v, ok := c.Get(); !ok || len(v) != 1 {
		t.Fatalf("get = %v %v", v, ok)
	}
	c.Invalidate()
	if _, ok := c.Get(); ok {
		t.Fatal("invalidate failed")
	}
}

func TestMdcItemCacheBuildAndStale(t *testing.T) {
	var c mdcItemCache
	calls := 0
	build := func() *mdcItemIndex {
		calls++
		return mdc.EmptyItemIndex()
	}
	c.Get(time.Hour, build)
	c.Get(time.Hour, build)
	if calls != 1 {
		t.Fatalf("builds = %d", calls)
	}
	// Force stale: next Get returns stale and triggers async rebuild.
	c.mu.Lock()
	c.at = time.Now().Add(-2 * time.Hour)
	c.mu.Unlock()
	c.Get(time.Hour, build)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if calls == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if calls != 2 {
		t.Fatalf("async rebuild did not run, calls = %d", calls)
	}
}

func TestStrmIndexCacheAndBackfillFlag(t *testing.T) {
	var c strmIndexCache
	now := time.Now()
	if _, ok := c.Get(now); ok {
		t.Fatal("expected miss")
	}
	c.Set(map[string]string{"u": "lib"}, now)
	if m, ok := c.Get(now); !ok || m["u"] != "lib" {
		t.Fatalf("get = %v %v", m, ok)
	}
	if !c.BeginBackfill() || c.BeginBackfill() {
		t.Fatal("backfill flag wrong")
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
	var c folderStrmCache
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

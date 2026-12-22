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

func TestMdcItemCacheWaitsForInitialBuild(t *testing.T) {
	var c mdcItemCache
	started := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	build := func() *mdcItemIndex {
		calls++
		close(started)
		<-release
		idx := mdc.EmptyItemIndex()
		idx.Rel["G/test"] = mdc.ItemInfo{ID: 42}
		return idx
	}
	firstCh := make(chan *mdcItemIndex, 1)
	go func() { firstCh <- c.Get(time.Hour, build) }()
	<-started
	secondCh := make(chan *mdcItemIndex, 1)
	go func() { secondCh <- c.Get(time.Hour, build) }()
	select {
	case idx := <-secondCh:
		t.Fatalf("second Get returned before initial build finished: %+v", idx)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	first := <-firstCh
	second := <-secondCh
	if first == nil || second == nil || first.Rel["G/test"].ID != 42 || second.Rel["G/test"].ID != 42 {
		t.Fatalf("first=%+v second=%+v", first, second)
	}
	if calls != 1 {
		t.Fatalf("builds = %d", calls)
	}
}

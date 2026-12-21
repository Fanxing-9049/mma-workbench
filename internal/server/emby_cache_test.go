package server

import (
	"testing"
	"time"
)

func TestEmbyListCachePutGetAndCap(t *testing.T) {
	var c embyListCache
	if _, ok := c.Get("missing"); ok {
		t.Fatal("unexpected hit")
	}
	c.Put("k", []map[string]any{{"id": 1}})
	rows, ok := c.Get("k")
	if !ok || len(rows) != 1 {
		t.Fatalf("get = %v %v", rows, ok)
	}
	for i := 0; i < embyListMaxSize+2; i++ {
		c.Put(string(rune('a'+i)), nil)
	}
	if len(c.entries) > embyListMaxSize+2 {
		t.Fatalf("entries = %d", len(c.entries))
	}
}

func TestEmbyListCacheSingleFlight(t *testing.T) {
	var c embyListCache
	ch := c.StartInflight("q")
	if got, ok := c.WaitInflight("q"); !ok || got != ch {
		t.Fatal("inflight not visible")
	}
	c.EndInflight("q", ch)
	select {
	case <-ch:
	default:
		t.Fatal("channel not closed")
	}
	if _, ok := c.WaitInflight("q"); ok {
		t.Fatal("inflight not cleared")
	}
}

func TestEmbyListCacheLibTypes(t *testing.T) {
	var c embyListCache
	if _, ok := c.CachedLibTypes(); ok {
		t.Fatal("expected miss")
	}
	c.SetLibTypes(map[string]string{"JAV": "movies"})
	m, ok := c.CachedLibTypes()
	if !ok || m["JAV"] != "movies" {
		t.Fatalf("lib types = %v %v", m, ok)
	}
	c.mu.Lock()
	c.libTypesAt = time.Now().Add(-6 * time.Minute)
	c.mu.Unlock()
	if _, ok := c.CachedLibTypes(); ok {
		t.Fatal("expected stale miss")
	}
}

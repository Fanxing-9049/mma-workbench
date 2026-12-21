package server

import (
	"testing"
	"time"
)

func TestVersionCacheGetPutEvict(t *testing.T) {
	var c versionCache
	if _, ok := c.Get("x"); ok {
		t.Fatal("unexpected hit")
	}
	c.Put("x", []Version{{ID: "a"}})
	got, ok := c.Get("x")
	if !ok || len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("get = %v %v", got, ok)
	}
	got[0].ID = "mutated"
	if again, _ := c.Get("x"); again[0].ID != "a" {
		t.Fatal("cache returned shared slice")
	}
	for i := 0; i < versionCacheMax+10; i++ {
		c.Put(string(rune(0x4e00+i)), nil)
	}
	if len(c.m) > versionCacheMax {
		t.Fatalf("entries = %d", len(c.m))
	}
}

func TestScanCacheGetPutClearForEach(t *testing.T) {
	var c scanCache
	if c.Get("/r") != nil {
		t.Fatal("unexpected hit")
	}
	c.Put("/r", &scanEntry{at: time.Now(), items: []FolderItem{{Rel: "a"}}})
	if c.Get("/r") == nil {
		t.Fatal("missing entry")
	}
	n := 0
	c.ForEach(func(e *scanEntry) { n += len(e.items) })
	if n != 1 {
		t.Fatalf("forEach items = %d", n)
	}
	c.Clear()
	if c.Get("/r") != nil {
		t.Fatal("clear failed")
	}
}

func TestCDNCacheGetPutEvict(t *testing.T) {
	var c cdnCache
	if _, ok := c.Get("k"); ok {
		t.Fatal("unexpected hit")
	}
	c.Put("k", "http://x/1")
	if loc, ok := c.Get("k"); !ok || loc != "http://x/1" {
		t.Fatalf("get = %q %v", loc, ok)
	}
	for i := 0; i < cdnCacheMax+10; i++ {
		c.Put(string(rune(0x4e00+i)), "loc")
	}
	if len(c.m) > cdnCacheMax {
		t.Fatalf("entries = %d", len(c.m))
	}
}

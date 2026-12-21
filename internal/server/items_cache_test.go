package server

import "testing"

func TestItemsCacheGetPutEvict(t *testing.T) {
	var c itemsCache
	if _, ok := c.Get("k"); ok {
		t.Fatal("unexpected hit")
	}
	c.Put("k", []byte("payload"))
	got, ok := c.Get("k")
	if !ok || string(got) != "payload" {
		t.Fatalf("get = %q %v", got, ok)
	}
	for i := 0; i < itemsCacheMax+10; i++ {
		c.Put(string(rune(0x4e00+i)), []byte("x"))
	}
	if len(c.items) > itemsCacheMax {
		t.Fatalf("entries = %d", len(c.items))
	}
}

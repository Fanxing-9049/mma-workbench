package server

import "testing"

func TestEmbySessionStoreWithLock(t *testing.T) {
	var c embySessionStore
	if c.Len() != 0 {
		t.Fatal("zero value should be empty")
	}
	c.WithLock(func(m map[string]*embyClientSession) {
		m["dev1"] = &embyClientSession{ID: "mma-dev1"}
	})
	if c.Len() != 1 {
		t.Fatalf("len = %d", c.Len())
	}
	c.WithLock(func(m map[string]*embyClientSession) {
		delete(m, "dev1")
	})
	if c.Len() != 0 {
		t.Fatal("delete failed")
	}
}

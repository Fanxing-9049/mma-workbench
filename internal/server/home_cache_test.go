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

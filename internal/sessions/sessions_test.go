package sessions

import (
	"testing"
	"time"
)

func TestStoreListPrunesAndFilters(t *testing.T) {
	var st Store
	now := time.Now()
	st.WithLock(func(m map[string]*ClientSession) {
		m["d1"] = &ClientSession{ID: "mma-d1", DeviceID: "d1", UserID: "u1", UserName: "alice", ItemID: "mv_a", ItemName: "A", ItemType: "Movie", UpdatedAt: now}
		m["d2"] = &ClientSession{ID: "mma-d2", UserID: "u2", ItemName: "B", UpdatedAt: now.Add(-10 * time.Minute)}
	})
	if st.Len() != 2 {
		t.Fatalf("Len = %d", st.Len())
	}
	// Non-admin u1 sees only own session; stale d2 pruned.
	out := st.List(300, "u1", false, "SID", now)
	if len(out) != 1 {
		t.Fatalf("user list = %#v", out)
	}
	s := out[0]
	if s["Id"] != "mma-d1" || s["DeviceId"] != "d1" {
		t.Fatalf("session = %#v", s)
	}
	np := s["NowPlayingItem"].(map[string]any)
	if np["Id"] != "mv_a" || np["ServerId"] != "SID" {
		t.Fatalf("np = %#v", np)
	}
	ps := s["PlayState"].(map[string]any)
	if ps["PlayMethod"] != "DirectPlay" || ps["CanSeek"] != true {
		t.Fatalf("playstate = %#v", ps)
	}
	if st.Len() != 1 {
		t.Fatalf("stale session not pruned: %d", st.Len())
	}
	// Admin sees remaining session regardless of owner.
	if out := st.List(300, "admin", true, "SID", now); len(out) != 1 {
		t.Fatalf("admin list = %#v", out)
	}
	// Short ActiveWithinSeconds drops the remaining session.
	if out := st.List(1, "u1", false, "SID", now.Add(5*time.Second)); len(out) != 0 {
		t.Fatalf("active window list = %#v", out)
	}
}

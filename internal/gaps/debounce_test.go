package gaps

import (
	"testing"
	"time"
)

func TestCacheClearDeferredCoalescesBeforeRefresh(t *testing.T) {
	svc := NewService(Deps{})
	defer svc.Close()
	old := time.Now().Add(-time.Hour)
	svc.cur = &snapshot{at: old, stats: map[string]any{}}
	svc.refreshDelay = 25 * time.Millisecond

	svc.CacheClearDeferred()
	svc.CacheClearDeferred()
	svc.CacheClearDeferred()

	svc.snapMu.RLock()
	stale := svc.cur.stale
	timer := svc.refreshTimer
	svc.snapMu.RUnlock()
	if stale {
		t.Fatal("deferred clear must not mark snapshot stale before debounce")
	}
	if timer == nil {
		t.Fatal("deferred clear must schedule one debounce timer")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		svc.snapMu.RLock()
		cur := svc.cur
		svc.snapMu.RUnlock()
		if cur != nil && cur.at.After(old) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("debounced refresh did not rebuild snapshot")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCacheClearImmediateMarksStale(t *testing.T) {
	svc := NewService(Deps{})
	defer svc.Close()
	svc.cur = &snapshot{at: time.Now(), stats: map[string]any{}}
	svc.CacheClear()
	svc.snapMu.RLock()
	stale := svc.cur != nil && svc.cur.stale
	svc.snapMu.RUnlock()
	if !stale {
		t.Fatal("immediate clear must mark snapshot stale")
	}
}

func TestCacheClearDeferredWithoutSnapshotDoesNotSchedule(t *testing.T) {
	svc := NewService(Deps{})
	defer svc.Close()
	svc.CacheClearDeferred()
	svc.snapMu.RLock()
	timer := svc.refreshTimer
	svc.snapMu.RUnlock()
	if timer != nil {
		t.Fatal("no snapshot means no debounce timer")
	}
}

package store

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWriteQueueZeroValueSerializes(t *testing.T) {
	var q WriteQueue
	var inCritical atomic.Int32
	var maxInCritical atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.Lock()
			n := inCritical.Add(1)
			for {
				m := maxInCritical.Load()
				if n <= m || maxInCritical.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(200 * time.Microsecond)
			inCritical.Add(-1)
			q.Unlock()
		}()
	}
	wg.Wait()
	if maxInCritical.Load() != 1 {
		t.Fatalf("max concurrent holders = %d", maxInCritical.Load())
	}
	if q.Pending() != 0 {
		t.Fatalf("pending after drain = %d", q.Pending())
	}
}

func TestWriteQueueDo(t *testing.T) {
	var q WriteQueue
	want := errors.New("boom")
	if err := q.Do(func() error { return want }); !errors.Is(err, want) {
		t.Fatalf("Do err = %v", err)
	}
	if q.Pending() != 0 {
		t.Fatalf("pending = %d", q.Pending())
	}
}

func TestWriteQueueFIFO(t *testing.T) {
	var q WriteQueue
	q.Lock()
	order := make(chan int, 3)
	for i := 0; i < 3; i++ {
		i := i
		go func() {
			q.Lock()
			order <- i
			q.Unlock()
		}()
		// Give each waiter time to enqueue on the channel.
		time.Sleep(20 * time.Millisecond)
	}
	q.Unlock()
	for want := 0; want < 3; want++ {
		if got := <-order; got != want {
			t.Fatalf("acquisition order: got %d want %d", got, want)
		}
	}
}

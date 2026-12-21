package store

import (
	"sync"
	"sync/atomic"
)

// WriteQueue serializes database writes through a FIFO token channel. Unlike a
// sync.Mutex it hands the write turn to waiters in arrival order, so a long
// scan transaction cannot starve a small user-data write. The zero value is
// ready to use.
type WriteQueue struct {
	mu   sync.Mutex
	tok  chan struct{}
	wait atomic.Int64 // goroutines currently waiting or holding the turn
}

func (q *WriteQueue) channel() chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.tok == nil {
		q.tok = make(chan struct{}, 1)
		q.tok <- struct{}{}
	}
	return q.tok
}

// Lock acquires the write turn, waiting in FIFO order.
func (q *WriteQueue) Lock() {
	q.wait.Add(1)
	<-q.channel()
}

// Unlock releases the write turn.
func (q *WriteQueue) Unlock() {
	q.channel() <- struct{}{}
	q.wait.Add(-1)
}

// Do runs fn while holding the write turn.
func (q *WriteQueue) Do(fn func() error) error {
	q.Lock()
	defer q.Unlock()
	return fn()
}

// Pending reports how many goroutines are holding or waiting for the turn.
func (q *WriteQueue) Pending() int64 { return q.wait.Load() }

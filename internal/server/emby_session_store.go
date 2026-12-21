package server

import "sync"

// embySessionStore owns the active Emby client sessions reported by
// /Sessions/Playing. The zero value is usable.
type embySessionStore struct {
	mu sync.Mutex
	m  map[string]*embyClientSession
}

// WithLock runs fn with exclusive access to the session map. The map is
// initialized lazily on first use.
func (c *embySessionStore) WithLock(fn func(m map[string]*embyClientSession)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*embyClientSession{}
	}
	fn(c.m)
}

// Len returns the number of tracked sessions.
func (c *embySessionStore) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

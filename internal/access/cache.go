package access

import (
	"sync"
	"time"
)

// StrmIndexCache caches the strm URL -> library name index for 60s and guards
// the one-at-a-time background backfill.
type StrmIndexCache struct {
	mu          sync.Mutex
	m           map[string]string
	at          time.Time
	backfilling bool
}

// StrmIndexCacheTTL is how long a built strm index stays fresh.
const StrmIndexCacheTTL = 60 * time.Second

// Get returns the cached index when fresh.
func (c *StrmIndexCache) Get(now time.Time) (map[string]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m != nil && now.Sub(c.at) < StrmIndexCacheTTL {
		return c.m, true
	}
	return nil, false
}

// Set stores a freshly built index.
func (c *StrmIndexCache) Set(m map[string]string, at time.Time) {
	c.mu.Lock()
	c.m, c.at = m, at
	c.mu.Unlock()
}

// BeginBackfill claims the backfill slot; false when already running.
func (c *StrmIndexCache) BeginBackfill() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.backfilling {
		return false
	}
	c.backfilling = true
	return true
}

// EndBackfill releases the backfill slot.
func (c *StrmIndexCache) EndBackfill() {
	c.mu.Lock()
	c.backfilling = false
	c.mu.Unlock()
}

// Invalidate forces the next Get to rebuild.
func (c *StrmIndexCache) Invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// FolderStrmCache caches the set of strm URLs found in folder-library scans.
type FolderStrmCache struct {
	mu  sync.Mutex
	set map[string]bool
	at  time.Time
}

// FolderStrmCacheTTL is how long the folder strm URL set stays fresh.
const FolderStrmCacheTTL = 60 * time.Second

// Allowed reports whether u is in the cached set, rebuilding it with build
// (under the lock) when missing or stale.
func (c *FolderStrmCache) Allowed(u string, build func() map[string]bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.set == nil || time.Since(c.at) > FolderStrmCacheTTL {
		c.set = build()
		c.at = time.Now()
	}
	return c.set[u]
}

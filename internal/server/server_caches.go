package server

import (
	"sync"
	"time"

	"mma/internal/mdc"
)

// overviewCache caches the legacy (non-catalog) Emby overview payload for
// 120 seconds unless forced.
type overviewCache struct {
	mu  sync.Mutex
	v   *embyOverviewCache
	at  time.Time
	set bool
}

const overviewCacheTTL = 120 * time.Second

// Get returns the cached overview when fresh (or when force is false and set).
func (c *overviewCache) Get(force bool) (map[string]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !force && c.set && time.Since(c.at) < overviewCacheTTL {
		return c.v.data, true
	}
	return nil, false
}

// Set stores a fresh overview payload.
func (c *overviewCache) Set(out map[string]any) {
	c.mu.Lock()
	c.v = &embyOverviewCache{data: out}
	c.at = time.Now()
	c.set = true
	c.mu.Unlock()
}

// Invalidate marks the cache stale.
func (c *overviewCache) Invalidate() {
	c.mu.Lock()
	c.set = false
	c.mu.Unlock()
}

// mdcDirsCache caches the MDC task target_path -> (id, number) map for 120s.
type mdcDirsCache struct {
	mu  sync.Mutex
	v   map[string][]any
	at  time.Time
	set bool
}

const mdcDirsCacheTTL = 120 * time.Second

// Get returns the cached dir map when fresh.
func (c *mdcDirsCache) Get() (map[string][]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.set && time.Since(c.at) < mdcDirsCacheTTL {
		return c.v, true
	}
	return nil, false
}

// Set stores a fresh dir map.
func (c *mdcDirsCache) Set(mp map[string][]any) {
	c.mu.Lock()
	c.v, c.at, c.set = mp, time.Now(), true
	c.mu.Unlock()
}

// Invalidate marks the cache stale.
func (c *mdcDirsCache) Invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// mdcItemCache holds the MDC task index with stale-while-revalidate refresh.
type mdcItemCache struct {
	mu       sync.Mutex
	v        *mdcItemIndex
	at       time.Time
	building bool
}

// Get returns the current index. The first call builds synchronously; when the
// entry is older than ttl it triggers an async rebuild and returns the stale
// index. Concurrent callers while a build is in flight get an empty index.
func (c *mdcItemCache) Get(ttl time.Duration, build func() *mdcItemIndex) *mdcItemIndex {
	c.mu.Lock()
	if c.v != nil {
		if time.Since(c.at) >= ttl && !c.building {
			c.building = true
			go func() {
				idx := build()
				c.Set(idx)
			}()
		}
		v := c.v
		c.mu.Unlock()
		return v
	}
	if c.building {
		c.mu.Unlock()
		return mdc.EmptyItemIndex()
	}
	c.building = true
	c.mu.Unlock()
	idx := build()
	c.Set(idx)
	return idx
}

// Set stores a freshly built index and clears the building flag.
func (c *mdcItemCache) Set(idx *mdcItemIndex) {
	c.mu.Lock()
	c.v, c.at, c.building = idx, time.Now(), false
	c.mu.Unlock()
}

// strmIndexCache caches the strm URL -> library name index for 60s and guards
// the one-at-a-time background backfill.
type strmIndexCache struct {
	mu          sync.Mutex
	m           map[string]string
	at          time.Time
	backfilling bool
}

const strmIndexCacheTTL = 60 * time.Second

// Get returns the cached index when fresh.
func (c *strmIndexCache) Get(now time.Time) (map[string]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m != nil && now.Sub(c.at) < strmIndexCacheTTL {
		return c.m, true
	}
	return nil, false
}

// Set stores a freshly built index.
func (c *strmIndexCache) Set(m map[string]string, at time.Time) {
	c.mu.Lock()
	c.m, c.at = m, at
	c.mu.Unlock()
}

// BeginBackfill claims the backfill slot; false when already running.
func (c *strmIndexCache) BeginBackfill() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.backfilling {
		return false
	}
	c.backfilling = true
	return true
}

// EndBackfill releases the backfill slot.
func (c *strmIndexCache) EndBackfill() {
	c.mu.Lock()
	c.backfilling = false
	c.mu.Unlock()
}

// Invalidate forces the next Get to rebuild.
func (c *strmIndexCache) Invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// folderStrmCache caches the set of strm URLs found in folder-library scans.
type folderStrmCache struct {
	mu  sync.Mutex
	set map[string]bool
	at  time.Time
}

const folderStrmCacheTTL = 60 * time.Second

// Allowed reports whether u is in the cached set, rebuilding it with build
// (under the lock) when missing or stale.
func (c *folderStrmCache) Allowed(u string, build func() map[string]bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.set == nil || time.Since(c.at) > folderStrmCacheTTL {
		c.set = build()
		c.at = time.Now()
	}
	return c.set[u]
}

// diskCache caches per-mount disk usage (15s TTL, 3s when a mount errored).
type diskCache struct {
	mu  sync.Mutex
	v   []map[string]any
	at  time.Time
	ttl time.Duration
}

// Get returns the cached disk list when fresh.
func (c *diskCache) Get() ([]map[string]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.v != nil && time.Since(c.at) < c.ttl {
		return c.v, true
	}
	return nil, false
}

// Set stores a fresh disk list with its TTL.
func (c *diskCache) Set(v []map[string]any, ttl time.Duration) {
	c.mu.Lock()
	c.v, c.at, c.ttl = v, time.Now(), ttl
	c.mu.Unlock()
}

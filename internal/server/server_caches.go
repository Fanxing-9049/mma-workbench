package server

import (
	"sync"
	"time"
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
// statsCache owns the 60s dashboard stats cache. The zero value is usable.
type statsCache struct {
	mu sync.Mutex
	v  *Stats
	at time.Time
}

func (c *statsCache) Get(ttl time.Duration, build func() *Stats) *Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.v == nil || time.Since(c.at) > ttl {
		c.v = build()
		c.at = time.Now()
	}
	return c.v
}

func (c *statsCache) Invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

func (c *statsCache) Set(v *Stats) {
	c.mu.Lock()
	c.v = v
	c.at = time.Now()
	c.mu.Unlock()
}

type mdcItemCache struct {
	mu       sync.Mutex
	cond     *sync.Cond
	v        *mdcItemIndex
	at       time.Time
	building bool
}

// Get returns the current index. The first call builds synchronously; concurrent
// callers wait for that first build instead of receiving an empty index. When
// the entry is older than ttl it triggers an async rebuild and returns the
// stale index.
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
		if c.cond == nil {
			c.cond = sync.NewCond(&c.mu)
		}
		for c.v == nil && c.building {
			c.cond.Wait()
		}
		if c.v != nil {
			v := c.v
			c.mu.Unlock()
			return v
		}
	}
	c.building = true
	c.mu.Unlock()
	idx := build()
	c.Set(idx)
	return idx
}

// Invalidate marks the cached index stale; the next Get triggers an async rebuild.
func (c *mdcItemCache) Invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// Set stores a freshly built index and clears the building flag.
func (c *mdcItemCache) Set(idx *mdcItemIndex) {
	c.mu.Lock()
	c.v, c.at, c.building = idx, time.Now(), false
	if c.cond != nil {
		c.cond.Broadcast()
	}
	c.mu.Unlock()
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

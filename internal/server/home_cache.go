package server

import (
	"sync"
	"time"
)

// homeRowsTTL bounds how long the catalog-backed home rows (latest/hero) are
// served from memory. The cache key also embeds the catalog generation and the
// allowed-library fingerprint, so invalidation and per-user scoping are exact.
const homeRowsTTL = 60 * time.Second

type homeRowEntry struct {
	at  time.Time
	val map[string]any
}

// homeCache owns the home-screen caches (latest, per-library latest and MDC
// latest). The zero value is usable.
type homeCache struct {
	mu     sync.Mutex
	latest *homeLatestCache
	lib    map[string]*homeLibCache
	mdc    *homeMdcCache
	rows   map[string]homeRowEntry
}

// Rows returns a cached catalog-backed home row payload.
func (c *homeCache) Rows(key string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.rows[key]
	if !ok || time.Since(e.at) > homeRowsTTL {
		return nil
	}
	return e.val
}

// SetRows stores a catalog-backed home row payload.
func (c *homeCache) SetRows(key string, val map[string]any) {
	c.mu.Lock()
	if c.rows == nil {
		c.rows = map[string]homeRowEntry{}
	}
	c.rows[key] = homeRowEntry{at: time.Now(), val: val}
	c.mu.Unlock()
}

// Latest returns the cached home latest payload, if any.
func (c *homeCache) Latest() *homeLatestCache {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest
}

// SetLatest stores the home latest payload.
func (c *homeCache) SetLatest(v *homeLatestCache) {
	c.mu.Lock()
	c.latest = v
	c.mu.Unlock()
}

// Lib returns the cached per-library latest payload.
func (c *homeCache) Lib(name string) *homeLibCache {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lib[name]
}

// SetLib stores the per-library latest payload.
func (c *homeCache) SetLib(name string, v *homeLibCache) {
	c.mu.Lock()
	if c.lib == nil {
		c.lib = map[string]*homeLibCache{}
	}
	c.lib[name] = v
	c.mu.Unlock()
}

// Mdc returns the cached MDC latest payload.
func (c *homeCache) Mdc() *homeMdcCache {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mdc
}

// SetMdc stores the MDC latest payload.
func (c *homeCache) SetMdc(v *homeMdcCache) {
	c.mu.Lock()
	c.mdc = v
	c.mu.Unlock()
}

// Clear drops the latest and per-library caches (MDC cache is left alone,
// matching the previous homeCachesClear behavior).
func (c *homeCache) Clear() {
	c.mu.Lock()
	c.latest = nil
	c.lib = map[string]*homeLibCache{}
	c.rows = nil
	c.mu.Unlock()
}

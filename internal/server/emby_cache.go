package server

import (
	"sync"
	"time"
)

// embyListCacheEntry is one cached Emby list query result.
type embyListCacheEntry struct {
	at   time.Time
	rows []map[string]any
}

// embyListCache owns the Emby compatibility list cache, single-flight map and
// the 5-minute library CollectionType cache. The zero value is usable.
type embyListCache struct {
	mu         sync.Mutex
	entries    map[string]*embyListCacheEntry
	inflight   map[string]chan struct{}
	libTypes   map[string]string
	libTypesAt time.Time
}

const (
	embyListTTL     = 60 * time.Second
	embyListMaxSize = 20
)

// Get returns a cached list result if it is still fresh.
func (c *embyListCache) Get(key string) ([]map[string]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok && time.Since(e.at) < embyListTTL {
		return e.rows, true
	}
	return nil, false
}

// WaitInflight returns the in-flight channel for key if another request is
// already running that query.
func (c *embyListCache) WaitInflight(key string) (chan struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.inflight[key]
	return ch, ok
}

// StartInflight registers this request as the single-flight owner.
func (c *embyListCache) StartInflight(key string) chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight == nil {
		c.inflight = map[string]chan struct{}{}
	}
	ch := make(chan struct{})
	c.inflight[key] = ch
	return ch
}

// EndInflight clears the single-flight entry and wakes waiters.
func (c *embyListCache) EndInflight(key string, ch chan struct{}) {
	c.mu.Lock()
	delete(c.inflight, key)
	c.mu.Unlock()
	close(ch)
}

// Put stores a list result, flushing the cache when it grows past the cap.
func (c *embyListCache) Put(key string, rows []map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*embyListCacheEntry{}
	}
	if len(c.entries) > embyListMaxSize {
		c.entries = map[string]*embyListCacheEntry{}
	}
	c.entries[key] = &embyListCacheEntry{at: time.Now(), rows: rows}
}

// CachedLibTypes returns the library CollectionType map if still fresh.
func (c *embyListCache) CachedLibTypes() (map[string]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.libTypes != nil && time.Since(c.libTypesAt) < 5*time.Minute {
		return c.libTypes, true
	}
	return nil, false
}

// SetLibTypes stores a freshly computed CollectionType map.
func (c *embyListCache) SetLibTypes(m map[string]string) {
	c.mu.Lock()
	c.libTypes = m
	c.libTypesAt = time.Now()
	c.mu.Unlock()
}

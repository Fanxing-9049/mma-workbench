package server

import (
	"sort"
	"sync"
	"time"
)

// versionCache owns the itemVersions cache (300s TTL, LRU-ish eviction by
// insertion sequence). The zero value is usable.
type versionCache struct {
	mu  sync.Mutex
	m   map[string]*verCacheEntry
	seq int64
}

const (
	versionCacheTTL   = 300 * time.Second
	versionCacheMax   = 2000
	versionCacheEvict = 500
)

// Get returns a fresh copy of the cached version list.
func (c *versionCache) Get(iid string) ([]Version, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[iid]; ok && time.Since(e.at) < versionCacheTTL {
		return append([]Version(nil), e.versions...), true
	}
	return nil, false
}

// Put stores a version list, evicting the oldest entries when over the cap.
func (c *versionCache) Put(iid string, out []Version) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*verCacheEntry{}
	}
	c.seq++
	c.m[iid] = &verCacheEntry{at: time.Now(), seq: c.seq, versions: out}
	if len(c.m) > versionCacheMax {
		type kv struct {
			k string
			s int64
		}
		all := make([]kv, 0, len(c.m))
		for k, e := range c.m {
			all = append(all, kv{k, e.seq})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].s < all[j].s })
		for i := 0; i < len(all) && i < versionCacheEvict; i++ {
			delete(c.m, all[i].k)
		}
	}
}

// cdnCache owns the strm 302 Location cache (90s TTL).
type cdnCache struct {
	mu sync.Mutex
	m  map[string]*cdnEntry
}

const (
	cdnCacheTTL   = 90 * time.Second
	cdnCacheMax   = 64
	cdnCacheEvict = 16
)

// Get returns a fresh cached Location.
func (c *cdnCache) Get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok && time.Since(e.at) < cdnCacheTTL {
		return e.loc, true
	}
	return "", false
}

// Put stores a Location, evicting the oldest entries when over the cap.
func (c *cdnCache) Put(key, loc string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*cdnEntry{}
	}
	c.m[key] = &cdnEntry{loc: loc, at: time.Now()}
	if len(c.m) > cdnCacheMax {
		type kv struct {
			k string
			t time.Time
		}
		all := make([]kv, 0, len(c.m))
		for k, e := range c.m {
			all = append(all, kv{k, e.at})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
		for i := 0; i < len(all) && i < cdnCacheEvict; i++ {
			delete(c.m, all[i].k)
		}
	}
}

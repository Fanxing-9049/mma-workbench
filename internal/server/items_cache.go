package server

import (
	"sort"
	"sync"
	"time"
)

// itemsCacheEntry is one cached /api/emby/items payload.
type itemsCacheEntry struct {
	t       time.Time
	payload []byte
}

const (
	itemsCacheTTL   = 120 * time.Second
	itemsCacheMax   = 300
	itemsCacheEvict = 100
)

// itemsCache owns the /api/emby/items response cache (120s TTL, evicts the
// oldest 100 entries when it grows past 300). The zero value is usable.
type itemsCache struct {
	mu    sync.Mutex
	items map[string]*itemsCacheEntry
}

// Get returns a fresh cached payload.
func (c *itemsCache) Get(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hit, ok := c.items[key]; ok && time.Since(hit.t) < itemsCacheTTL {
		return hit.payload, true
	}
	return nil, false
}

// Put stores a payload and evicts the oldest entries when over the cap.
func (c *itemsCache) Put(key string, payload []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]*itemsCacheEntry{}
	}
	c.items[key] = &itemsCacheEntry{t: time.Now(), payload: payload}
	if len(c.items) > itemsCacheMax {
		type kv struct {
			k string
			t time.Time
		}
		all := make([]kv, 0, len(c.items))
		for k, e := range c.items {
			all = append(all, kv{k, e.t})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
		for i := 0; i < len(all) && i < itemsCacheEvict; i++ {
			delete(c.items, all[i].k)
		}
	}
}

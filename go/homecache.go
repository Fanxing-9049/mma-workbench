package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type homeCacheEntry struct {
	At   int64          `json:"at"`
	Data map[string]any `json:"data"`
}

var (
	homeCacheMu         sync.Mutex
	homeCacheMap        = map[string]homeCacheEntry{}
	homeCacheRefreshing = map[string]bool{}
	homeCacheLoaded     bool
)

func homeCacheFile() string { return filepath.Join(DataDir, "mma_home_cache.json") }

func loadHomeCacheDiskLocked() {
	if homeCacheLoaded {
		return
	}
	homeCacheLoaded = true
	b, err := os.ReadFile(homeCacheFile())
	if err != nil {
		return
	}
	var m map[string]homeCacheEntry
	if json.Unmarshal(b, &m) == nil {
		for k, v := range m {
			if v.Data != nil {
				homeCacheMap[k] = v
			}
		}
	}
}

func saveHomeCacheDiskLocked() {
	b, err := json.Marshal(homeCacheMap)
	if err != nil {
		return
	}
	path := homeCacheFile()
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		_ = os.Rename(tmp, path)
	}
}

func homeCacheInvalidatePrefix(prefix string) {
	homeCacheMu.Lock()
	loadHomeCacheDiskLocked()
	changed := false
	for k := range homeCacheMap {
		if strings.HasPrefix(k, prefix) {
			delete(homeCacheMap, k)
			changed = true
		}
	}
	if changed {
		saveHomeCacheDiskLocked()
	}
	homeCacheMu.Unlock()
	homeContinueCache.Lock()
	homeContinueCache.val = nil
	homeContinueCache.Unlock()
}

func homeCacheGet(key string, ttl time.Duration, loader func() map[string]any) map[string]any {
	homeCacheMu.Lock()
	loadHomeCacheDiskLocked()
	if e, ok := homeCacheMap[key]; ok && e.Data != nil {
		if time.Since(time.Unix(e.At, 0)) > ttl && !homeCacheRefreshing[key] {
			homeCacheRefreshing[key] = true
			go func() {
				d := loader()
				homeCacheMu.Lock()
				defer homeCacheMu.Unlock()
				homeCacheRefreshing[key] = false
				if d == nil || lenAnyItems(d) == 0 {
					if lenAnyItems(homeCacheMap[key].Data) > 0 {
						return
					}
				}
				homeCacheMap[key] = homeCacheEntry{At: time.Now().Unix(), Data: d}
				saveHomeCacheDiskLocked()
			}()
		}
		out := e.Data
		homeCacheMu.Unlock()
		return out
	}
	homeCacheMu.Unlock()

	d := loader()
	if d == nil {
		d = map[string]any{"items": []any{}}
	}
	homeCacheMu.Lock()
	homeCacheMap[key] = homeCacheEntry{At: time.Now().Unix(), Data: d}
	saveHomeCacheDiskLocked()
	homeCacheMu.Unlock()
	return d
}

func lenAnyItems(m map[string]any) int {
	if m == nil {
		return 0
	}
	switch v := m["items"].(type) {
	case []map[string]any:
		return len(v)
	case []any:
		return len(v)
	}
	return 0
}

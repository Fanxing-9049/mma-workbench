package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// ---- progress.json ----

type progressStore struct {
	mu   sync.Mutex
	path string
}

func (p *progressStore) loadLocked() map[string]any {
	b, err := os.ReadFile(p.path)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func progKey(iid, ver string) string {
	if ver != "" {
		return iid + "|" + ver
	}
	return iid
}

func (p *progressStore) get(iid, ver string) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.loadLocked()
	v, ok := d[progKey(iid, ver)]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}

func (p *progressStore) set(iid, ver string, ticks int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.loadLocked()
	k := progKey(iid, ver)
	if ticks > 0 {
		d[k] = ticks
	} else {
		delete(d, k)
	}
	if len(d) > 3000 {
		n := 0
		for kk := range d {
			delete(d, kk)
			n++
			if n >= 500 {
				break
			}
		}
	}
	if dir := filepath.Dir(p.path); dir != "" && dir != "." {
		os.MkdirAll(dir, 0o755)
	}
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	os.Rename(tmp, p.path)
}

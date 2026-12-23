package server

import (
	"errors"
	"mma/internal/store"
	"time"
)

// disksInfo reports per-disk usage. statfs runs with a 2s timeout per mount
// (an unresponsive fuse mount such as a hung cloud drive must not stall
// /api/config) and the whole result is cached for 15s (3s if any disk errored).
func (s *Server) disksInfo() []map[string]any {
	if out, ok := s.diskC.Get(); ok {
		return out
	}
	type usage struct {
		total, used, free uint64
		err               error
	}
	out := []map[string]any{}
	hadErr := false
	for _, d := range s.cfgSnap().Disks {
		if d.Name == "MDC 数据" && !s.mdcEnabled() {
			continue
		}
		ch := make(chan usage, 1)
		go func(path string) {
			t, u, f, e := store.DiskUsage(path)
			ch <- usage{t, u, f, e}
		}(d.Host)
		var u usage
		select {
		case u = <-ch:
		case <-time.After(2 * time.Second):
			u.err = errors.New("statfs 超时（挂载点无响应）")
		}
		if u.err != nil {
			hadErr = true
			out = append(out, map[string]any{"name": d.Name, "path": d.Host, "error": u.err.Error()})
			continue
		}
		out = append(out, map[string]any{"name": d.Name, "path": d.Host, "total": u.total, "used": u.used, "free": u.free})
	}
	ttl := 15 * time.Second
	if hadErr {
		ttl = 3 * time.Second
	}
	s.diskC.Set(out, ttl)
	return out
}

// disksInfoPublic strips filesystem paths for unprivileged viewers.
func (s *Server) disksInfoPublic() []map[string]any {
	out := []map[string]any{}
	for _, d := range s.disksInfo() {
		m := map[string]any{"name": d["name"]}
		for _, k := range []string{"total", "used", "free", "error"} {
			if v, ok := d[k]; ok {
				m[k] = v
			}
		}
		out = append(out, m)
	}
	return out
}

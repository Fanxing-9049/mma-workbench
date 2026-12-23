package server

import (
	"path/filepath"
	"strconv"
	"time"
)

func (c *Catalog) catalogLibraryByName(name string) (Library, bool) {
	for _, l := range c.s.getLibraries() {
		if l.Name == name {
			return l, true
		}
	}
	return Library{}, false
}

func (s *Server) catalogLibraryByName(name string) (Library, bool) {
	for _, l := range s.getLibraries() {
		if l.Name == name {
			return l, true
		}
	}
	return Library{}, false
}

func (c *Catalog) catalogItemMap(r map[string]any) map[string]any {
	id := mapStr(r, "public_id")
	hostPath := mapStr(r, "host_path")
	folder := filepath.Dir(hostPath)
	if hostPath == "" {
		folder = ""
	}
	premiere := ""
	if v, ok := mapInt64(r, "premiere_date"); ok && v > 0 {
		premiere = time.Unix(v, 0).Format("2006-01-02")
	}
	year, _ := mapInt64(r, "year")
	hasPoster := mapInt64Must(r, "has_poster") > 0
	hasOverview := mapInt64Must(r, "has_overview") > 0
	out := map[string]any{
		"id": id, "name": mapStr(r, "title"), "path": hostPath, "folder": folder,
		"lib": mapStr(r, "lib"), "num": mapStr(r, "num"),
		"year": year, "premiere": premiere,
		"has_poster": hasPoster, "has_overview": hasOverview,
		"has_nfo":         mapInt64Must(r, "nfo_mtime") > 0 || hasOverview,
		"has_poster_file": hasPoster,
		"poster":          "/api/emby/poster?id=" + id + "&v=" + strconv.FormatInt(mapInt64Must(r, "poster_ver"), 10),
		"local":           true,
		"series_key":      mapStr(r, "series_key"),
		"season_no":       mapInt64Must(r, "season_no"),
	}
	eligible, info, linked := c.s.mdcItemState(map[string]any{
		"lib": mapStr(r, "lib"), "rel_dir": mapStr(r, "rel_dir"),
		"num": mapStr(r, "num"), "title": mapStr(r, "title"),
	})
	applyMdcState(out, eligible, info, linked)
	wel, winfo, wmatched := c.s.westernItemState(map[string]any{
		"lib": mapStr(r, "lib"), "rel_dir": mapStr(r, "rel_dir"),
	})
	applyWesternState(out, wel, winfo, wmatched)
	return out
}

func (c *Catalog) items(lib, filter, term string, page, size int, allowed map[string]bool) map[string]any {
	if c == nil || c.q == nil {
		return map[string]any{"total": int64(0), "page": page, "size": size, "items": []map[string]any{}, "sid": ""}
	}
	return c.q.Items(lib, filter, term, page, size, allowed)
}

func (c *Catalog) overview() map[string]any {
	if c == nil || c.q == nil {
		return map[string]any{"total": int64(0), "no_poster": int64(0), "no_overview": int64(0), "libs": []map[string]any{}, "ts": float64(time.Now().Unix())}
	}
	return c.q.Overview()
}

// ---- HTTP handlers ----

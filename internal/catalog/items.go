package catalog

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type cacheEntry struct {
	at  time.Time
	val map[string]any
}

// Reader runs catalog item list queries with a short-lived result cache.
// decorate turns a raw row into the API item shape.
type Reader struct {
	db       *sql.DB
	cacheMu  sync.Mutex
	cache    map[string]cacheEntry
	gen      uint64
	decorate func(map[string]any) map[string]any
}

// NewReader builds a Reader over db.
func NewReader(db *sql.DB, decorate func(map[string]any) map[string]any) *Reader {
	if decorate == nil {
		decorate = func(m map[string]any) map[string]any { return m }
	}
	return &Reader{db: db, cache: map[string]cacheEntry{}, decorate: decorate}
}

// Invalidate drops all cached pages and bumps the generation so in-flight
// queries do not repopulate stale results.
// Generation reports the current cache generation; callers can use it as a
// cheap catalog fingerprint for derived caches.
func (r *Reader) Generation() uint64 {
	if r == nil {
		return 0
	}
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()
	return r.gen
}

func (r *Reader) Invalidate() {
	if r == nil {
		return
	}
	r.cacheMu.Lock()
	r.cache = map[string]cacheEntry{}
	r.gen++
	r.cacheMu.Unlock()
}

func (r *Reader) Items(lib, filter, term string, page, size int, allowed map[string]bool) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 24
	}
	if size > 60 {
		size = 60
	}
	allowedKey := "*"
	if allowed != nil {
		names := make([]string, 0, len(allowed))
		for n := range allowed {
			names = append(names, n)
		}
		sort.Strings(names)
		allowedKey = strings.Join(names, ",")
	}
	key := fmt.Sprintf("%s|%s|%s|%d|%d|%s", lib, filter, term, page, size, allowedKey)
	r.cacheMu.Lock()
	if hit, ok := r.cache[key]; ok && time.Since(hit.at) < 30*time.Second {
		r.cacheMu.Unlock()
		return hit.val
	}
	itemsGenSnapshot := r.gen
	r.cacheMu.Unlock()
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	ftsFrom := "item i join library l on l.id=i.library_id"
	if lib != "" {
		where = append(where, "l.name=?")
		args = append(args, lib)
	}
	where, args = AppendAllowedLibFilter(where, args, "l.name", allowed)
	switch filter {
	case "any":
		where = append(where, "(i.has_poster=0 or i.has_overview=0)")
	case "overview":
		where = append(where, "i.has_overview=0")
	case "poster":
		where = append(where, "i.has_poster=0")
	}
	if term != "" {
		if len([]rune(term)) >= 3 {
			q := `"` + strings.ReplaceAll(term, `"`, "") + `"`
			// CROSS JOIN forces FTS5 to drive the query. Without it SQLite
			// scans every item and probes item_fts per row, which turns a
			// no-library search into tens of seconds on a 170k-item catalog.
			ftsFrom = "item_fts f cross join item i on i.id=f.rowid cross join library l on l.id=i.library_id"
			where = append(where, "f.item_fts match ?")
			args = append(args, q)
		} else {
			like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
			where = append(where, "(i.title like ? or i.num like ?)")
			args = append(args, like, like)
		}
	}
	wq := strings.Join(where, " and ")
	var total int64
	_ = r.db.QueryRow("select count(*) from "+ftsFrom+" where "+wq, args...).Scan(&total)
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := QueryMaps(r.db, `select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from `+ftsFrom+` where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	// One aggregate query for the whole page instead of two queries per row.
	counts := map[int64][2]int{}
	if len(rows) > 0 {
		ids := make([]any, 0, len(rows))
		ph := make([]string, 0, len(rows))
		for _, row := range rows {
			id, _ := MapInt64(row, "id")
			ids = append(ids, id)
			ph = append(ph, "?")
		}
		for _, cr := range QueryMaps(r.db, "select item_id, count(*) as mc, coalesce(sum(case when episode_no>0 then 1 else 0 end),0) as ec from media_file where item_id in ("+strings.Join(ph, ",")+") group by item_id", ids...) {
			counts[MapInt64Must(cr, "item_id")] = [2]int{int(MapInt64Must(cr, "mc")), int(MapInt64Must(cr, "ec"))}
		}
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		it := r.decorate(row)
		id, _ := MapInt64(row, "id")
		cc := counts[id]
		mc, ec := cc[0], cc[1]
		it["media_count"] = mc
		it["episode_count"] = ec
		it["is_series"] = mc > 0 && ec > 0
		items = append(items, it)
	}
	out := map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": ""}
	r.cacheMu.Lock()
	if r.gen == itemsGenSnapshot {
		if len(r.cache) > 80 {
			r.cache = map[string]cacheEntry{}
		}
		r.cache[key] = cacheEntry{at: time.Now(), val: out}
	}
	r.cacheMu.Unlock()
	return out
}

package server

import (
	"fmt"
	"mma/internal/store"
	"mma/internal/userdata"
	"sort"
	"strings"
	"time"
)

func (s *Server) homeCachesClear() {
	s.homeC.Clear()
}

// ---- home / history / favorites ----

func (s *Server) catalogPlayHistory(limit int, userKey string, allowed map[string]bool) map[string]any {
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if userKey == "" {
		userKey = "default"
	}
	hist := s.userQueryMaps(`select item_id, media_file_id, position_ms, last_event, play_count, last_played_at
		from play_history where user_key=? order by last_played_at desc`, userKey)
	ids := make([]int64, 0, len(hist))
	for _, h := range hist {
		ids = append(ids, mapInt64Must(h, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	items := make([]map[string]any, 0, len(hist))
	total, today := 0, 0
	dayStart := time.Now().Truncate(24 * time.Hour).Unix()
	for _, h := range hist {
		it := rowsByID[mapInt64Must(h, "item_id")]
		if it == nil {
			continue
		}
		lib := mapStr(it, "lib")
		if !userdata.LibAllowed(allowed, lib) {
			continue
		}
		total++
		lp := mapInt64Must(h, "last_played_at")
		if lp >= dayStart {
			today++
		}
		if len(items) >= limit {
			continue
		}
		pub := mapStr(it, "public_id")
		items = append(items, map[string]any{
			"id":             pub,
			"name":           mapStr(it, "title"),
			"num":            mapStr(it, "num"),
			"lib":            lib,
			"poster":         "/api/emby/image?id=" + pub + "&kind=poster",
			"position_ms":    mapInt64Must(h, "position_ms"),
			"last_event":     mapStr(h, "last_event"),
			"play_count":     mapInt64Must(h, "play_count"),
			"last_played_at": lp,
			"path":           mapStr(it, "host_path"),
		})
	}
	return map[string]any{"items": items, "total": total, "today": today}
}

func (s *Server) catalogFavorites(page, size int, term, userKey string, allowed map[string]bool) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 60
	}
	if size > 200 {
		size = 200
	}
	if userKey == "" {
		userKey = "default"
	}
	favs := s.userQueryMaps(`select item_id, updated_at from item_user where user_key=? and favorite=1 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(favs))
	for _, f := range favs {
		ids = append(ids, mapInt64Must(f, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	needle := strings.ToLower(term)
	type favEntry struct {
		row  map[string]any
		at   int64
		date int64
	}
	matched := make([]favEntry, 0, len(favs))
	seen := map[int64]bool{}
	for _, f := range favs {
		id := mapInt64Must(f, "item_id")
		if seen[id] {
			continue
		}
		it := rowsByID[id]
		if it == nil {
			continue
		}
		if !userdata.LibAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		if term != "" {
			if !strings.Contains(strings.ToLower(mapStr(it, "title")), needle) &&
				!strings.Contains(strings.ToLower(mapStr(it, "num")), needle) {
				continue
			}
		}
		seen[id] = true
		matched = append(matched, favEntry{row: it, at: mapInt64Must(f, "updated_at"), date: mapInt64Must(it, "date_created")})
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].at != matched[j].at {
			return matched[i].at > matched[j].at
		}
		return matched[i].date > matched[j].date
	})
	total := len(matched)
	startIdx := (page - 1) * size
	if startIdx > total {
		startIdx = total
	}
	endIdx := startIdx + size
	if endIdx > total {
		endIdx = total
	}
	items := make([]map[string]any, 0, endIdx-startIdx)
	c := s.catUsable()
	for _, m := range matched[startIdx:endIdx] {
		it := c.catalogItemMap(m.row)
		it["favorited_at"] = m.at
		items = append(items, it)
	}
	return map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": ""}
}

func (s *Server) catalogHomeLatest(limit int, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 18
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	scope := "today"
	cutoff := dayStart
	c := s.catUsable()
	if c == nil {
		return map[string]any{"items": []any{}, "ts": float64(now.Unix()), "sid": "", "total": 0, "scope": scope}
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.has_poster=1", "i.date_created>=?"}
	args := []any{cutoff}
	where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
	wq := strings.Join(where, " and ")
	var total int64
	_ = c.db.QueryRow("select count(distinct i.title) from item i join library l on l.id=i.library_id where "+wq, args...).Scan(&total)
	if total == 0 && cutoff == dayStart {
		scope = "week"
		cutoff = dayStart - 6*86400
		args = []any{cutoff}
		where = []string{"i.deleted_at=0", "l.enabled=1", "i.has_poster=1", "i.date_created>=?"}
		where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
		wq = strings.Join(where, " and ")
		_ = c.db.QueryRow("select count(distinct i.title) from item i join library l on l.id=i.library_id where "+wq, args...).Scan(&total)
	}
	rows := s.catQueryMaps(`select i.public_id, i.title, i.num, i.date_created, l.name as lib
		from item i join library l on l.id=i.library_id
		where `+wq+` order by i.date_created desc limit 400`, args...)
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "title")
		if nm == "" || seen[nm] {
			continue
		}
		seen[nm] = true
		ts := mapInt64Must(r, "date_created")
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		id := mapStr(r, "public_id")
		items = append(items, map[string]any{
			"id": id, "name": nm, "lib": mapStr(r, "lib"), "date": date, "num": catFirst(mapStr(r, "num"), numOf(nm)),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id),
		})
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": "", "total": total, "scope": scope}
}

func (s *Server) catalogHomeContinue(limit int, userKey string, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 20
	}
	if userKey == "" {
		userKey = "default"
	}
	progress := s.userQueryMaps(`select item_id, media_file_id, position_ms, duration_ms, updated_at
		from play_progress where user_key=? order by updated_at desc, media_file_id desc`, userKey)
	played := map[int64]bool{}
	for _, p := range s.userQueryMaps(`select item_id from item_user where user_key=? and played=1`, userKey) {
		played[mapInt64Must(p, "item_id")] = true
	}
	seen := map[int64]bool{}
	latest := make([]map[string]any, 0, len(progress))
	ids := make([]int64, 0, len(progress))
	for _, r := range progress {
		id := mapInt64Must(r, "item_id")
		if seen[id] {
			continue
		}
		seen[id] = true
		if played[id] {
			continue
		}
		latest = append(latest, r)
		ids = append(ids, id)
	}
	rowsByID := s.catItemRowsByIDs(ids)
	items := []map[string]any{}
	total := 0
	for _, r := range latest {
		it := rowsByID[mapInt64Must(r, "item_id")]
		if it == nil {
			continue
		}
		lib := mapStr(it, "lib")
		if !userdata.LibAllowed(allowed, lib) {
			continue
		}
		total++
		if len(items) >= limit {
			continue
		}
		pos, dur := mapInt64Must(r, "position_ms"), mapInt64Must(r, "duration_ms")
		pct := 0
		if dur > 0 {
			pct = int(float64(pos) / float64(dur) * 100)
			if pct > 99 {
				pct = 99
			}
			if pct < 0 {
				pct = 0
			}
		}
		id := mapStr(it, "public_id")
		items = append(items, map[string]any{
			"id": id, "name": mapStr(it, "title"), "lib": lib, "num": catFirst(mapStr(it, "num"), numOf(mapStr(it, "title"))),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id), "progress": pct,
			"position_ticks": pos * 10000, "duration_ticks": dur * 10000,
		})
	}
	return map[string]any{"items": items, "ts": float64(time.Now().Unix()), "sid": "", "total": total}
}

func (s *Server) catalogHomeHero(limit int, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 8
	}
	now := time.Now()
	cutoff := now.Add(-7 * 24 * time.Hour).Unix()
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.has_poster=1", "i.date_created>=?"}
	args := []any{cutoff}
	where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
	wq := strings.Join(where, " and ")
	rows := s.catQueryMaps(`select i.public_id, i.title, i.num, i.year, i.runtime, i.overview, i.date_created, l.name as lib,
		exists(select 1 from artwork a where a.item_id=i.id and a.kind='backdrop') as has_backdrop
		from item i join library l on l.id=i.library_id
		where `+wq+` order by i.date_created desc limit 300`, args...)
	seen := map[string]int{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "title")
		if nm == "" {
			continue
		}
		idx, dup := seen[nm]
		if dup && catalogSeasonRank(mapStr(r, "num")) <= catalogSeasonRank(mapStr(items[idx], "num")) {
			continue
		}
		id := mapStr(r, "public_id")
		ts := mapInt64Must(r, "date_created")
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		poster := fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
		bg := poster
		if mapInt64Must(r, "has_backdrop") == 1 {
			bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop&v=2", id)
		}
		it := map[string]any{
			"id": id, "name": nm, "lib": mapStr(r, "lib"), "date": date, "num": catFirst(mapStr(r, "num"), numOf(nm)),
			"poster": poster, "bg": bg, "plot": store.CleanPlot(mapStr(r, "overview")), "year": mapStr(r, "year"),
			"runtime": mapStr(r, "runtime"), "studio": "", "tags": []string{},
		}
		if dup {
			items[idx] = it
		} else {
			seen[nm] = len(items)
			items = append(items, it)
		}
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": ""}
}

func (s *Server) catalogHomeLibLatest(libname string, limit int, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 18
	}
	if allowed != nil && !allowed[libname] {
		return map[string]any{"items": []any{}, "lib": libname, "ts": float64(time.Now().Unix()), "sid": ""}
	}
	query := func(requirePoster bool) []map[string]any {
		posterCond := ""
		if requirePoster {
			posterCond = " and i.has_poster=1"
		}
		return s.catQueryMaps(`select i.public_id, i.title, i.num, i.date_created, i.has_poster,
			exists(select 1 from artwork a where a.item_id=i.id and a.kind='backdrop') as has_backdrop
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1`+posterCond+` and l.name=? order by i.date_created desc limit 120`, libname)
	}
	rows := query(true)
	if len(rows) == 0 {
		rows = query(false)
	}
	seen := map[string]int{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "title")
		if nm == "" {
			continue
		}
		idx, dup := seen[nm]
		if dup && catalogSeasonRank(mapStr(r, "num")) <= catalogSeasonRank(mapStr(items[idx], "num")) {
			continue
		}
		id := mapStr(r, "public_id")
		ts := mapInt64Must(r, "date_created")
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		poster := ""
		if mapInt64Must(r, "has_poster") == 1 {
			poster = fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
		}
		bg := poster
		if mapInt64Must(r, "has_backdrop") == 1 {
			bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop&v=2", id)
		}
		it := map[string]any{
			"id": id, "name": nm, "lib": libname, "date": date, "num": catFirst(mapStr(r, "num"), numOf(nm)),
			"poster": poster, "bg": bg,
		}
		if dup {
			items[idx] = it
		} else {
			seen[nm] = len(items)
			items = append(items, it)
		}
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "lib": libname, "ts": float64(time.Now().Unix()), "sid": ""}
}

// ---- shots ----

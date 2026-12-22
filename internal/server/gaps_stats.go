package server

import (
	"fmt"
	"log"
	"strings"
	"time"
)

func (s *Server) gapCount(q string, args ...any) int64 {
	c := s.catUsable()
	if c == nil {
		return 0
	}
	var n int64
	if err := c.db.QueryRow(q, args...).Scan(&n); err != nil {
		log.Printf("[gaps] count: %v", err)
	}
	return n
}

func (s *Server) gapComputeStats(idx *gapMdcIndex) map[string]any {
	if idx == nil {
		idx = &gapMdcIndex{rel: map[string]gapTaskInfo{}, num: map[string]gapTaskInfo{}}
	}
	c := s.catUsable()
	if c == nil {
		return map[string]any{"ts": time.Now().Unix()}
	}
	var total, noPoster, noOverview, missingAny int64
	_ = c.db.QueryRow(`select count(*),
		coalesce(sum(case when i.has_poster=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_overview=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_poster=0 or i.has_overview=0 then 1 else 0 end),0)
		from item i join library l on l.id=i.library_id where i.deleted_at=0 and l.enabled=1`).Scan(&total, &noPoster, &noOverview, &missingAny)

	var javTotal, linked, failed int64
	rows, err := c.db.Query(`select coalesce(i.num,''), l.name, coalesce(i.rel_dir,'')
		from item i join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1 and ` + gapJavCond)
	if err == nil {
		for rows.Next() {
			var num, lib, rel string
			if rows.Scan(&num, &lib, &rel) != nil {
				continue
			}
			javTotal++
			key := lib + "/" + itemFolderRel(rel)
			hit, ok := idx.rel[key]
			if !ok {
				nn := strings.ToUpper(strings.TrimSpace(num))
				if nn != "" {
					hit, ok = idx.num[nn]
				}
			}
			if ok {
				linked++
				if hit.status == -1 || hit.status == -2 {
					failed++
				}
			}
		}
		rows.Close()
	}
	return map[string]any{
		"total":           total,
		"no_poster":       noPoster,
		"no_overview":     noOverview,
		"missing_any":     missingAny,
		"jav_total":       javTotal,
		"mdc_linked":      linked,
		"mdc_unlinked":    javTotal - linked,
		"mdc_failed":      failed,
		"mdc_task_failed": idx.failedTasks,
		"ts":              time.Now().Unix(),
	}
}

func (s *Server) gapStats(force bool) map[string]any {
	snap := s.gapGetSnapshot(force)
	out := make(map[string]any, len(snap.stats)+3)
	for k, v := range snap.stats {
		out[k] = v
	}
	out["refreshing"] = s.gapIsRefreshing()
	out["built_at"] = snap.at.Unix()
	return out
}

func gapStatInt(stats map[string]any, key string) int64 {
	switch v := stats[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

func (s *Server) gapItemsCachePut(key string, out map[string]any) {
	s.gap.itemsMu.Lock()
	if s.gap.items == nil {
		s.gap.items = map[string]gapItemsCacheEntry{}
	}
	if len(s.gap.items) >= gapItemsCacheMax {
		s.gap.items = map[string]gapItemsCacheEntry{}
	}
	s.gap.items[key] = gapItemsCacheEntry{at: time.Now(), val: out}
	s.gap.itemsMu.Unlock()
}

func (s *Server) gapItems(lib, filter, term string, page, size int) map[string]any {
	key := fmt.Sprintf("%s|%s|%s|%d|%d", lib, filter, term, page, size)
	s.gap.itemsMu.Lock()
	if e, ok := s.gap.items[key]; ok && time.Since(e.at) < gapItemsCacheTTL {
		val := e.val
		s.gap.itemsMu.Unlock()
		return val
	}
	s.gap.itemsMu.Unlock()
	var snap *gapSnapshot
	if strings.HasPrefix(filter, "mdc_") {
		snap = s.gapGetSnapshot(false)
	}
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	if lib != "" {
		where = append(where, "l.name=?")
		args = append(args, lib)
	}
	switch filter {
	case "poster":
		where = append(where, "i.has_poster=0")
	case "overview":
		where = append(where, "i.has_overview=0")
	case "any":
		where = append(where, "(i.has_poster=0 or i.has_overview=0)")
	case "mdc_unlinked":
		where = append(where, gapJavCond, "not "+gapLinkedCond)
	case "mdc_linked":
		where = append(where, gapJavCond, gapLinkedCond)
	case "mdc_failed":
		where = append(where, gapJavCond, gapFailedCond)
	}
	ftsFrom := "item i join library l on l.id=i.library_id"
	if term != "" {
		if len([]rune(term)) >= 3 {
			q := `"` + strings.ReplaceAll(term, `"`, "") + `"`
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
	override := int64(-1)
	hasStats := false
	if snap != nil {
		_, hasStats = snap.stats["total"]
	}
	if snap != nil && hasStats && lib == "" && term == "" {
		switch filter {
		case "mdc_unlinked":
			override = gapStatInt(snap.stats, "mdc_unlinked")
		case "mdc_linked":
			override = gapStatInt(snap.stats, "mdc_linked")
		case "mdc_failed":
			override = gapStatInt(snap.stats, "mdc_failed")
		}
	}
	if override >= 0 {
		total = override
		if total == 0 {
			out := map[string]any{"total": int64(0), "page": page, "size": size, "items": []map[string]any{}, "filter": filter}
			s.gapItemsCachePut(key, out)
			return out
		}
	} else {
		total = s.gapCount("select count(*) from "+ftsFrom+" where "+wq, args...)
	}
	c := s.catUsable()
	if c == nil {
		return map[string]any{"total": 0, "page": page, "size": size, "items": []map[string]any{}, "filter": filter}
	}
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := c.queryMaps(`select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from `+ftsFrom+` where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, c.catalogItemMap(r))
	}
	out := map[string]any{"total": total, "page": page, "size": size, "items": items, "filter": filter}
	s.gapItemsCachePut(key, out)
	return out
}

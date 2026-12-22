package server

import (
	"mma/internal/store"
	"strings"
	"time"
)

func (s *Server) homeLibLatest(libname string, limit int) map[string]any {
	if limit == 0 {
		limit = 18
	}
	limit = store.ClampInt(limit, 4, 30)
	libs := s.getLibraries()
	var lib *Library
	for i := range libs {
		if libs[i].Name == libname {
			lib = &libs[i]
			break
		}
	}
	if lib == nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": unixFloat(time.Now()), "sid": ""}
	}
	if lib.Source != "emby" {
		return s.scanFolderLibrary(*lib, limit)
	}
	hit := s.homeC.Lib(libname)
	if hit != nil && time.Since(hit.t) < 60*time.Second {
		items := hit.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "lib": libname, "ts": unixFloat(hit.t), "sid": s.embyServerID()}
	}
	pat := strings.TrimRight(lib.Path, "/") + "/%"
	db, err := s.embyDB()
	if err != nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": unixFloat(time.Now()), "sid": "", "error": err.Error()}
	}
	rows, err := queryMaps(db, "select Id, Name, Path, DateCreated from MediaItems where type=5 and Path like ?"+
		" and Images like '%Primary%' order by DateCreated desc limit 120", pat)
	if err != nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": unixFloat(time.Now()), "sid": "", "error": err.Error()}
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "Name")
		if seen[nm] {
			continue
		}
		seen[nm] = true
		ts, _ := mapInt64(r, "DateCreated")
		date := ""
		if ts != 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": nm, "lib": libname, "date": date,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
		if len(items) >= 24 {
			break
		}
	}
	now := time.Now()
	s.homeC.SetLib(libname, &homeLibCache{t: now, items: items})
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "lib": libname, "ts": unixFloat(now), "sid": s.embyServerID()}
}

// homeLatest mirrors home_latest(limit): recently added Emby movies with posters, deduped by name.

func (s *Server) homeLatest(limit int) map[string]any {
	if limit == 0 {
		limit = 24
	}
	limit = store.ClampInt(limit, 4, 40)
	v := s.homeC.Latest()
	if v != nil && time.Since(v.at) < 60*time.Second {
		items := v.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "ts": v.ts, "sid": v.sid}
	}
	if !s.embyDBOk() {
		return map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""}
	}
	elibs := s.embyPageLibraries()
	lw, lwa := s.embyLibsWhere(elibs)
	db, err := s.embyDB()
	if err != nil {
		return map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""}
	}
	rows, err := queryMaps(db, "select Id, Name, Path, DateCreated from MediaItems where type=5 and "+lw+
		" and Images like '%Primary%' order by DateCreated desc limit 400", lwa...)
	if err != nil {
		return map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""}
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "Name")
		if seen[nm] {
			continue
		}
		seen[nm] = true
		ts, _ := mapInt64(r, "DateCreated")
		date := ""
		if ts != 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": nm,
			"lib":    s.libOfPath(mapStr(r, "Path"), elibs),
			"date":   date,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
		if len(items) >= 40 {
			break
		}
	}
	now := time.Now()
	sid := s.embyServerID()
	full := &homeLatestCache{at: now, ts: unixFloat(now), sid: sid, items: items}
	s.homeC.SetLatest(full)
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "ts": full.ts, "sid": sid}
}

// homeMdcLatest mirrors home_mdc_latest(limit): recently scraped MDC tasks with existing posters.

func (s *Server) homeMdcLatest(limit int) map[string]any {
	if limit == 0 {
		limit = 18
	}
	limit = store.ClampInt(limit, 4, 30)
	v := s.homeC.Mdc()
	if v != nil && time.Since(v.at) < 60*time.Second {
		items := v.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "ts": v.ts}
	}
	const P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	items := []map[string]any{}
	db, err := s.mdcDB()
	if err == nil {
		if rows, err := queryMaps(db, "select id, number, title, image_result, target_path, created_at from task "+
			"where status=2 and image_result is not null and image_result != '' order by id desc limit 300"); err == nil {
			for _, r := range rows {
				p := orEmpty(jsonObj(mapStr(r, "image_result"))["poster"])
				if p == "" {
					continue
				}
				hp := s.hostPath(p)
				if hp == "" || !store.FileExists(hp) {
					continue
				}
				lib := ""
				tp := mapStr(r, "target_path")
				if strings.HasPrefix(tp, P) && len(tp) > len(P) {
					runes := []rune(tp[len(P):])
					if len(runes) > 0 {
						lib = "小姐姐" + string(runes[0])
					}
				}
				created := mapStr(r, "created_at")
				tm := ""
				if len(created) >= 16 {
					tm = strings.ReplaceAll(created[5:16], "T", " ")
				}
				id, _ := mapInt64(r, "id")
				items = append(items, map[string]any{
					"id": id, "number": mapStr(r, "number"), "title": mapStr(r, "title"), "lib": lib,
					"time": tm, "poster": "/img?p=" + store.PyQuote(p, "/"),
				})
				if len(items) >= 30 {
					break
				}
			}
		}
	}
	now := time.Now()
	full := &homeMdcCache{at: now, ts: unixFloat(now), items: items}
	s.homeC.SetMdc(full)
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "ts": full.ts}
}

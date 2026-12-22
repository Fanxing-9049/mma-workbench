package server

import (
	"mma/internal/userdata"
	"net/http"
	"strings"
)

func (s *Server) embyLatest(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	libName := ""
	if pid := strings.TrimSpace(r.URL.Query().Get("ParentId")); strings.HasPrefix(pid, "lib_") {
		libName = s.embyLibNameByPublicID(strings.TrimPrefix(pid, "lib_"))
	}
	// Ordered by date desc, so fetching a small multiple of Limit is enough to
	// cover duplicate series rows while avoiding a full-catalog scan per call.
	rows := s.embyQueryRowsN(r, libName, "", "", "i.date_created desc, i.id desc", limit*4+40)
	items := []map[string]any{}
	seen := map[string]bool{}
	for _, row := range rows {
		var dto map[string]any
		if mapInt64Must(row, "ec") > 0 {
			lib := mapStr(row, "lib")
			key := embySeriesKeyOf(row)
			sid := embySeriesID(lib, key)
			if seen[sid] {
				continue
			}
			seen[sid] = true
			rows := s.embySeriesRows(r, lib, key)
			if len(rows) == 0 {
				rows = []map[string]any{row}
			}
			dto = s.embySeriesDTO(embySeriesGroup{rows: rows}, r)
		} else {
			dto = s.embyMovieDTO(row, r)
		}
		items = append(items, dto)
		if len(items) >= limit {
			break
		}
	}
	writeJSON(w, 200, items)
}

func (s *Server) embyResume(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	c := s.catUsable()
	items := []map[string]any{}
	seenID := map[string]bool{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	prog := s.userQueryMaps(`select item_id, media_file_id, position_ms from play_progress
		where user_key=? and position_ms>0 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(prog))
	for _, pr := range prog {
		ids = append(ids, mapInt64Must(pr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	for _, pr := range prog {
		if len(items) >= limit {
			break
		}
		it := rowsByID[mapInt64Must(pr, "item_id")]
		if it == nil || !userdata.LibAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		fid := mapInt64Must(pr, "media_file_id")
		files := s.catQueryMaps("select * from media_file where id=? limit 1", fid)
		if len(files) == 0 {
			continue
		}
		var dto map[string]any
		if mapInt64Must(files[0], "episode_no") > 0 {
			all := s.embyEpisodeFilesFor(r, row, files[0])
			if len(all) > 0 {
				dto = s.embyEpisodeDTOWithFiles(all[0].item, all[0].file, all, r)
			} else {
				dto = s.embyEpisodeDTO(row, files[0], r)
			}
		} else {
			dto = s.embyMovieDTO(row, r)
		}
		dto["UserData"] = map[string]any{"PlaybackPositionTicks": mapInt64Must(pr, "position_ms") * 10000, "Played": false}
		if id, _ := dto["Id"].(string); id != "" {
			if seenID[id] {
				continue
			}
			seenID[id] = true
		}
		items = append(items, dto)
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

func (s *Server) embyNextUp(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	c := s.catUsable()
	items := []map[string]any{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	prog := s.userQueryMaps(`select item_id, media_file_id, position_ms from play_progress
		where user_key=? and position_ms>0 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(prog))
	for _, pr := range prog {
		ids = append(ids, mapInt64Must(pr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	seenSeries := map[string]bool{}
	matched := 0
	for _, pr := range prog {
		if len(items) >= limit || matched >= 100 {
			break
		}
		it := rowsByID[mapInt64Must(pr, "item_id")]
		if it == nil || !userdata.LibAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		matched++
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		files := s.catQueryMaps("select * from media_file where id=? and item_id=? limit 1", mapInt64Must(pr, "media_file_id"), mapInt64Must(row, "id"))
		if len(files) == 0 || mapInt64Must(files[0], "episode_no") <= 0 {
			continue
		}
		lib := mapStr(row, "lib")
		key := embySeriesKeyOf(row)
		sk := lib + "\x00" + key
		if seenSeries[sk] {
			continue
		}
		seenSeries[sk] = true
		seriesRows := s.embySeriesRows(r, lib, key)
		eps := s.embyEpisodesForRows(r, seriesRows)
		season := embyFileSeason(row, files[0])
		epNo := int(mapInt64Must(files[0], "episode_no"))
		cur := -1
		for i, ep := range eps {
			sn, _ := ep["ParentIndexNumber"].(int)
			en, _ := ep["IndexNumber"].(int)
			if sn == season && en == epNo {
				cur = i
				break
			}
		}
		if cur < 0 {
			continue
		}
		for i := cur + 1; i < len(eps); i++ {
			ud, _ := eps[i]["UserData"].(map[string]any)
			if played, _ := ud["Played"].(bool); played {
				continue
			}
			items = append(items, eps[i])
			break
		}
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

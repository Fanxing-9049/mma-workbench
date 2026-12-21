package server

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

func (s *Server) embyItemsList(w http.ResponseWriter, r *http.Request, parent string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	q := r.URL.Query()
	if parent == "" {
		parent = q.Get("ParentId")
	}
	start := parseLimit(q.Get("StartIndex"), 0)
	if start < 0 {
		start = 0
	}
	limit := parseLimit(q.Get("Limit"), 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	types := strings.ToLower(q.Get("IncludeItemTypes"))
	term := strings.TrimSpace(catFirst(q.Get("SearchTerm"), q.Get("NameStartsWith"), q.Get("q")))
	libName := ""
	if strings.HasPrefix(parent, "lib_") {
		libName = s.embyLibNameByPublicID(strings.TrimPrefix(parent, "lib_"))
	}
	if strings.HasPrefix(parent, "sr_") {
		s.embySeriesChildren(w, r, parent, start, limit)
		return
	}
	if strings.HasPrefix(parent, "se_") {
		s.embySeasonEpisodes(w, r, parent, start, limit)
		return
	}
	if types != "" && embyTypesUnsupported(types) {
		writeJSON(w, 200, map[string]any{"Items": []map[string]any{}, "TotalRecordCount": 0, "StartIndex": start, "HasMore": false})
		return
	}
	rows := s.embyQueryRows(r, libName, term, "", "i.sort_title, i.id")
	if g := strings.TrimSpace(catFirst(q.Get("GenreIds"), q.Get("Genres"))); g != "" {
		want := map[string]bool{}
		for _, x := range strings.Split(g, ",") {
			if x = strings.ToLower(strings.TrimSpace(x)); x != "" {
				want[x] = true
			}
		}
		kept := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			for _, rg := range jsonStrArr(mapStr(row, "genres")) {
				if want[strings.ToLower(strings.TrimSpace(rg))] {
					kept = append(kept, row)
					break
				}
			}
		}
		rows = kept
	}
	if y := strings.TrimSpace(catFirst(q.Get("Years"), q.Get("Year"))); y != "" {
		want := map[string]bool{}
		for _, x := range strings.Split(y, ",") {
			if x = strings.TrimSpace(x); x != "" {
				want[x] = true
			}
		}
		kept := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			if want[strings.TrimSpace(mapStr(row, "year"))] {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	if strings.Contains(types, "episode") {
		eps := s.embyEpisodesForRows(r, rows)
		sort.SliceStable(eps, func(i, j int) bool {
			ni, _ := eps[i]["Name"].(string)
			nj, _ := eps[j]["Name"].(string)
			return strings.ToLower(ni) < strings.ToLower(nj)
		})
		writeJSON(w, 200, embyPage(eps, start, limit))
		return
	}
	// Sort lightweight entries first and materialise DTOs only for the page:
	// building a DTO per row runs per-item user-data queries (2 SQL calls each),
	// which made a full-library request take over a minute on large catalogs.
	type listEntry struct {
		sortName, name string
		row            map[string]any
		grp            *embySeriesGroup
	}
	all := []listEntry{}
	if types == "" || strings.Contains(types, "movie") {
		for _, row := range rows {
			if mapInt64Must(row, "ec") == 0 {
				title := mapStr(row, "title")
				all = append(all, listEntry{sortName: catFirst(mapStr(row, "sort_title"), title), name: title, row: row})
			}
		}
	}
	if types == "" || strings.Contains(types, "series") {
		groups := embyGroupSeries(rows)
		for i := range groups {
			g := groups[i]
			var rep map[string]any
			if len(g.rows) > 0 {
				rep = g.rows[0]
			}
			name := ""
			if rep != nil {
				name = embySeriesNameOf(rep)
			}
			all = append(all, listEntry{sortName: name, name: name, grp: &g})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		ni, nj := strings.ToLower(all[i].sortName), strings.ToLower(all[j].sortName)
		if ni == nj {
			ni, nj = strings.ToLower(all[i].name), strings.ToLower(all[j].name)
		}
		return ni < nj
	})
	total := len(all)
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := []map[string]any{}
	for _, e := range all[start:end] {
		if e.grp != nil {
			page = append(page, s.embySeriesDTO(*e.grp, r))
		} else {
			page = append(page, s.embyMovieDTO(e.row, r))
		}
	}
	writeJSON(w, 200, map[string]any{"Items": page, "TotalRecordCount": total, "StartIndex": start, "HasMore": end < total})
}

func (s *Server) embyQueryRows(r *http.Request, libName, term, only, order string) []map[string]any {
	return s.embyQueryRowsN(r, libName, term, only, order, 0)
}

// embyQueryRowsN is embyQueryRows with an optional SQL LIMIT (0 = unlimited).

func (s *Server) embyQueryRowsN(r *http.Request, libName, term, only, order string, sqlLimit int) []map[string]any {
	c := s.catUsable()
	if c == nil || c.db == nil {
		return nil
	}
	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%s|%d", s.reqUserKey(r), libName, term, only, order, sqlLimit)
	for {
		s.embyCacheMu.Lock()
		if e, ok := s.embyCache[cacheKey]; ok && time.Since(e.at) < 60*time.Second {
			rows := e.rows
			s.embyCacheMu.Unlock()
			return rows
		}
		// Single-flight: if another request is already running this exact
		// query, wait for it instead of launching a duplicate full scan.
		if ch, ok := s.embyInflight[cacheKey]; ok {
			s.embyCacheMu.Unlock()
			<-ch
			continue
		}
		if s.embyInflight == nil {
			s.embyInflight = map[string]chan struct{}{}
		}
		done := make(chan struct{})
		s.embyInflight[cacheKey] = done
		s.embyCacheMu.Unlock()
		defer func() {
			s.embyCacheMu.Lock()
			delete(s.embyInflight, cacheKey)
			s.embyCacheMu.Unlock()
			close(done)
		}()
		break
	}
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	if libName != "" {
		where = append(where, "l.name=?")
		args = append(args, libName)
	}
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(i.title like ? or i.num like ? or i.series_key like ? or i.rel_dir like ?)")
		args = append(args, like, like, like, like)
	}
	if only == "movie" {
		where = append(where, "coalesce(m.ec,0)=0")
	} else if only == "series" {
		where = append(where, "coalesce(m.ec,0)>0")
	}
	if order == "" {
		order = "i.sort_title, i.id"
	}
	// Whitelist ORDER BY: the clause is concatenated into SQL.
	switch order {
	case "i.sort_title, i.id", "i.date_created desc, i.id desc":
	default:
		order = "i.sort_title, i.id"
	}
	q := `select i.id,i.public_id,i.title,i.sort_title,i.num,i.year,i.premiere_date,i.overview,i.genres,i.has_poster,i.poster_ver,i.rel_dir,i.series_key,i.season_no,i.nfo_mtime,
		l.name as lib, l.public_id as lib_pid, coalesce(m.mc,0) as mc, coalesce(m.ec,0) as ec
		from item i join library l on l.id=i.library_id
		left join (select item_id,count(*) as mc,sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
		where ` + strings.Join(where, " and ") + ` order by ` + order
	if sqlLimit > 0 {
		q += " limit ?"
		args = append(args, sqlLimit)
	}
	rows := c.queryMaps(q, args...)
	s.embyCacheMu.Lock()
	if s.embyCache == nil {
		s.embyCache = map[string]*embyListCacheEntry{}
	}
	if len(s.embyCache) > 20 {
		s.embyCache = map[string]*embyListCacheEntry{}
	}
	s.embyCache[cacheKey] = &embyListCacheEntry{at: time.Now(), rows: rows}
	s.embyCacheMu.Unlock()
	return rows
}

func (s *Server) embyRowByPublic(pub string) map[string]any {
	c := s.catUsable()
	if c == nil || pub == "" {
		return nil
	}
	rows := c.queryMaps(`select i.*, l.name as lib, l.public_id as lib_pid,
		(select count(*) from media_file mf where mf.item_id=i.id) as mc,
		(select coalesce(sum(case when mf.episode_no>0 then 1 else 0 end),0) from media_file mf where mf.item_id=i.id) as ec
		from item i join library l on l.id=i.library_id where i.public_id=? and i.deleted_at=0 limit 1`, pub)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func (s *Server) embySeriesRows(r *http.Request, lib, key string) []map[string]any {
	c := s.catUsable()
	if c == nil || key == "" {
		return nil
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.series_key=?", "l.name=?"}
	args := []any{key, lib}
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	rows := c.queryMaps(`select i.*, l.name as lib, l.public_id as lib_pid,
		(select count(*) from media_file mf where mf.item_id=i.id) as mc,
		(select coalesce(sum(case when mf.episode_no>0 then 1 else 0 end),0) from media_file mf where mf.item_id=i.id) as ec
		from item i join library l on l.id=i.library_id where `+strings.Join(where, " and ")+` order by i.season_no, i.id`, args...)
	return rows
}

func (s *Server) embyItemsRoute(w http.ResponseWriter, r *http.Request, rest string) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) > 1 && strings.HasPrefix(strings.ToLower(strings.Join(parts[1:], "/")), "images/") {
		// Emby Web loads <img src> without an auth header; item ids are opaque.
	} else if !s.embyRequireAuth(w, r) {
		return
	}
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, 404, "not found")
		return
	}
	switch strings.ToLower(parts[0]) {
	case "counts":
		s.embyCounts(w, r)
		return
	case "genres":
		s.embyGenres(w, r)
		return
	case "filters":
		s.embyFilters(w, r, false)
		return
	case "filters2":
		s.embyFilters(w, r, true)
		return
	}
	id := parts[0]
	if len(parts) == 1 {
		s.embyItemDetail(w, r, id)
		return
	}
	sub := strings.Join(parts[1:], "/")
	subL := strings.ToLower(sub)
	switch {
	case subL == "similar":
		s.embySimilar(w, r, id)
	case subL == "playbackinfo":
		s.embyPlaybackInfo(w, r, id)
	case subL == "download":
		s.embyStream(w, r, id)
	case subL == "refresh":
		if r.Method != http.MethodPost {
			writeErr(w, 405, "method not allowed")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case strings.HasPrefix(subL, "images/"):
		kind := sub[len("Images/"):]
		if i := strings.Index(kind, "/"); i >= 0 {
			kind = kind[:i]
		}
		s.embyImage(w, r, id, strings.ToLower(kind))
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) embyVideosRoute(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, 404, "not found")
		return
	}
	id := parts[0]
	sub := ""
	if len(parts) > 1 {
		sub = strings.Join(parts[1:], "/")
	}
	subL := strings.ToLower(sub)
	if fidStr, idxStr, ok := embySubtitleIndex(sub); ok {
		s.embySubtitleVTT(w, r, id, fidStr, idxStr)
		return
	}
	switch {
	case strings.HasPrefix(subL, "stream"):
		s.embyStream(w, r, id)
	case subL == "transcode":
		s.embyTranscode(w, r, id)
	case subL == "master.m3u8" || subL == "main.m3u8":
		s.embyHLSPlaylist(w, r, id)
	case strings.HasPrefix(subL, "seg_") && strings.HasSuffix(subL, ".ts"):
		s.embyHLSSegment(w, r, id, subL)
	case subL == "similar":
		s.embySimilar(w, r, id)
	case subL == "playbackinfo":
		s.embyPlaybackInfo(w, r, id)
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) embyShowsRoute(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, 404, "not found")
		return
	}
	if strings.EqualFold(parts[0], "NextUp") {
		s.embyNextUp(w, r)
		return
	}
	id := parts[0]
	sub := ""
	if len(parts) > 1 {
		sub = strings.Join(parts[1:], "/")
	}
	switch strings.ToLower(sub) {
	case "seasons":
		s.embySeriesSeasons(w, r, id)
	case "episodes":
		s.embySeriesEpisodes(w, r, id)
	case "":
		s.embyItemDetail(w, r, id)
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) embySeriesSeasons(w http.ResponseWriter, r *http.Request, id string) {
	lib, key, ok := embyParseSeriesID(id)
	if !ok {
		writeErr(w, 404, "series not found")
		return
	}
	rows := s.embySeriesRows(r, lib, key)
	out := s.embySeasonsForRows(rows, r)
	writeJSON(w, 200, map[string]any{"Items": out, "TotalRecordCount": len(out), "StartIndex": 0, "HasMore": false})
}

func (s *Server) embySeriesEpisodes(w http.ResponseWriter, r *http.Request, id string) {
	lib, key, ok := embyParseSeriesID(id)
	if !ok {
		writeErr(w, 404, "series not found")
		return
	}
	q := r.URL.Query()
	start := parseLimit(q.Get("StartIndex"), 0)
	limit := parseLimit(q.Get("Limit"), 100)
	if limit <= 0 {
		limit = 100
	}
	seasonFilter := -1
	legacyPub := ""
	if raw := q.Get("SeasonId"); raw != "" {
		if lib2, key2, sn, ok := embyParseSeasonID(raw); ok {
			if lib2 != lib || key2 != key {
				writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
				return
			}
			seasonFilter = sn
		} else if strings.HasPrefix(raw, "se_") {
			legacyPub = strings.TrimPrefix(raw, "se_")
		}
	}
	rows := s.embySeriesRows(r, lib, key)
	filtered := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if legacyPub != "" && mapStr(row, "public_id") != legacyPub {
			continue
		}
		filtered = append(filtered, row)
	}
	eps := s.embyEpisodesForRows(r, filtered)
	if seasonFilter >= 0 {
		kept := eps[:0]
		for _, ep := range eps {
			if sn, _ := ep["ParentIndexNumber"].(int); sn == seasonFilter {
				kept = append(kept, ep)
			}
		}
		eps = kept
	}
	writeJSON(w, 200, embyPage(eps, start, limit))
}

func (s *Server) embySeriesChildren(w http.ResponseWriter, r *http.Request, parent string, start, limit int) {
	lib, key, ok := embyParseSeriesID(parent)
	if !ok {
		writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
		return
	}
	rows := s.embySeriesRows(r, lib, key)
	items := s.embySeasonsForRows(rows, r)
	writeJSON(w, 200, embyPage(items, start, limit))
}

func embySortEpisodes(eps []map[string]any) {
	sort.SliceStable(eps, func(i, j int) bool {
		si, _ := eps[i]["ParentIndexNumber"].(int)
		sj, _ := eps[j]["ParentIndexNumber"].(int)
		if si == sj {
			ei, _ := eps[i]["IndexNumber"].(int)
			ej, _ := eps[j]["IndexNumber"].(int)
			return ei < ej
		}
		return si < sj
	})
}

func (s *Server) embySeasonEpisodes(w http.ResponseWriter, r *http.Request, seasonID string, start, limit int) {
	if lib, key, season, ok := embyParseSeasonID(seasonID); ok {
		rows := s.embySeriesRows(r, lib, key)
		all := s.embyEpisodesForRows(r, rows)
		items := all[:0]
		for _, ep := range all {
			if sn, _ := ep["ParentIndexNumber"].(int); sn == season {
				items = append(items, ep)
			}
		}
		writeJSON(w, 200, embyPage(items, start, limit))
		return
	}
	pub := strings.TrimPrefix(seasonID, "se_")
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	row := s.embyRowByPublic(pub)
	if row == nil {
		writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
		return
	}
	items := s.embyEpisodesForItem(row, r)
	embySortEpisodes(items)
	writeJSON(w, 200, embyPage(items, start, limit))
}

func (s *Server) embyItemDetail(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	switch {
	case strings.HasPrefix(id, "lib_"):
		pid := strings.TrimPrefix(id, "lib_")
		name := s.embyLibNameByPublicID(pid)
		allowed := false
		if name != "" {
			for _, l := range s.filteredLibraries(r) {
				if l.Name == name {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			writeErr(w, 404, "not found")
			return
		}
		ct := s.embyLibCollectionType(name)
		subviews := []string{"movies"}
		if ct == "tvshows" {
			subviews = []string{"series"}
		} else if ct == "" {
			subviews = []string{"movies", "series"}
		}
		writeJSON(w, 200, map[string]any{
			"Id": id, "Name": name, "Type": "CollectionFolder", "CollectionType": ct,
			"Subviews": subviews, "IsFolder": true,
			"ServerId": s.embyCompatServerID(), "ImageTags": map[string]any{}, "BackdropImageTags": []string{},
		})
		return
	case strings.HasPrefix(id, "sr_"):
		lib, key, ok := embyParseSeriesID(id)
		if !ok {
			writeErr(w, 404, "not found")
			return
		}
		rows := s.embySeriesRows(r, lib, key)
		if len(rows) == 0 {
			writeErr(w, 404, "not found")
			return
		}
		g := embySeriesGroup{rows: rows}
		writeJSON(w, 200, s.embySeriesDTO(g, r))
		return
	case strings.HasPrefix(id, "se_"):
		if lib, key, season, ok := embyParseSeasonID(id); ok {
			rows := s.embySeriesRows(r, lib, key)
			var found map[string]any
			uniq, _ := s.embyEpisodeUniq(rows)
			count := int64(len(uniq[season]))
			for _, row := range rows {
				seen := false
				files := s.catQueryMaps("select season_no, episode_no from media_file where item_id=? and episode_no>0", mapInt64Must(row, "id"))
				for _, f := range files {
					if embyFileSeason(row, f) == season {
						seen = true
						break
					}
				}
				if !seen {
					continue
				}
				if found == nil || (mapInt64Must(found, "has_poster") == 0 && mapInt64Must(row, "has_poster") == 1) {
					found = row
				}
			}
			if found == nil {
				writeErr(w, 404, "not found")
				return
			}
			writeJSON(w, 200, s.embySeasonDTO(found, r, count))
			return
		}
		pub := strings.TrimPrefix(id, "se_")
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			writeErr(w, 404, "not found")
			return
		}
		writeJSON(w, 200, s.embySeasonDTO(row, r, -1))
		return
	case strings.HasPrefix(id, "ep_"):
		pub, fid, ok := embyParseEpisodeID(id)
		if !ok {
			writeErr(w, 404, "not found")
			return
		}
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		all, row := s.embyEpisodeFilesForID(r, pub, fid)
		if row == nil {
			writeErr(w, 404, "not found")
			return
		}
		if len(all) == 0 {
			writeErr(w, 404, "not found")
			return
		}
		dto := s.embyEpisodeDTOWithFiles(all[0].item, all[0].file, all, r)
		dto["MediaSources"] = s.embyMediaSourcesForFiles(r, id, all)
		writeJSON(w, 200, dto)
		return
	default:
		pub := strings.TrimPrefix(id, "mv_")
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			writeErr(w, 404, "not found")
			return
		}
		dto := s.embyMovieDTO(row, r)
		dto["MediaSources"] = s.embyMediaSources(r, "mv_"+pub, pub, 0)
		writeJSON(w, 200, dto)
	}
}

type embyEpisodeFile struct {
	item map[string]any
	file map[string]any
}

func embyFileSeason(item, file map[string]any) int {
	season := int(mapInt64Must(file, "season_no"))
	if season <= 0 {
		season = int(mapInt64Must(item, "season_no"))
	}
	return season
}

func (s *Server) embyEpisodeFiles(r *http.Request, lib, key string, season, ep int) []embyEpisodeFile {
	rows := s.embySeriesRows(r, lib, key)
	out := []embyEpisodeFile{}
	for _, row := range rows {
		files := s.catQueryMaps("select * from media_file where item_id=? and episode_no=? order by is_primary desc, id", mapInt64Must(row, "id"), ep)
		for _, f := range files {
			if embyFileSeason(row, f) != season {
				continue
			}
			out = append(out, embyEpisodeFile{item: row, file: f})
		}
	}
	return out
}

func (s *Server) embyEpisodeFilesFor(r *http.Request, item, file map[string]any) []embyEpisodeFile {
	ep := int(mapInt64Must(file, "episode_no"))
	if ep <= 0 {
		return nil
	}
	return s.embyEpisodeFiles(r, mapStr(item, "lib"), embySeriesKeyOf(item), embyFileSeason(item, file), ep)
}

func (s *Server) embyEpisodeFilesForID(r *http.Request, pub string, fid int64) ([]embyEpisodeFile, map[string]any) {
	row := s.embyRowByPublic(pub)
	if row == nil {
		return nil, nil
	}
	files := s.catQueryMaps("select * from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(row, "id"))
	if len(files) == 0 {
		return nil, row
	}
	return s.embyEpisodeFilesFor(r, row, files[0]), row
}

func (s *Server) embyEpisodeUniq(rows []map[string]any) (map[int]map[int]bool, int) {
	out := map[int]map[int]bool{}
	total := 0
	for _, row := range rows {
		files := s.catQueryMaps("select season_no, episode_no from media_file where item_id=? and episode_no>0", mapInt64Must(row, "id"))
		for _, f := range files {
			sn := embyFileSeason(row, f)
			ep := int(mapInt64Must(f, "episode_no"))
			if out[sn] == nil {
				out[sn] = map[int]bool{}
			}
			if !out[sn][ep] {
				out[sn][ep] = true
				total++
			}
		}
	}
	return out, total
}

func (s *Server) embyEpisodesForRows(r *http.Request, rows []map[string]any) []map[string]any {
	type agg struct {
		item  map[string]any
		file  map[string]any
		files []embyEpisodeFile
	}
	idx := map[[2]int]int{}
	groups := []*agg{}
	for _, row := range rows {
		files := s.catQueryMaps("select * from media_file where item_id=? and episode_no>0 order by is_primary desc, id", mapInt64Must(row, "id"))
		for _, f := range files {
			season := embyFileSeason(row, f)
			ep := int(mapInt64Must(f, "episode_no"))
			k := [2]int{season, ep}
			ef := embyEpisodeFile{item: row, file: f}
			if i, ok := idx[k]; ok {
				groups[i].files = append(groups[i].files, ef)
				continue
			}
			idx[k] = len(groups)
			groups = append(groups, &agg{item: row, file: f, files: []embyEpisodeFile{ef}})
		}
	}
	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		out = append(out, s.embyEpisodeDTOWithFiles(g.item, g.file, g.files, r))
	}
	embySortEpisodes(out)
	return out
}

func (s *Server) embyImage(w http.ResponseWriter, r *http.Request, id, kind string) {
	kindLow := strings.ToLower(kind)
	pub := ""
	switch {
	case strings.HasPrefix(id, "sr_"):
		lib, key, ok := embyParseSeriesID(id)
		if ok {
			rows := s.embySeriesRows(r, lib, key)
			if len(rows) > 0 {
				pub = mapStr(rows[0], "public_id")
			}
		}
	case strings.HasPrefix(id, "ep_"):
		pub, _, _ = embyParseEpisodeID(id)
	case strings.HasPrefix(id, "se_"):
		if lib, key, season, ok := embyParseSeasonID(id); ok {
			for _, row := range s.embySeriesRows(r, lib, key) {
				if embySeasonNo(row) == season {
					pub = mapStr(row, "public_id")
					if mapInt64Must(row, "has_poster") == 1 {
						break
					}
				}
			}
		} else {
			pub = strings.TrimPrefix(id, "se_")
		}
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
	default:
		pub = id
	}
	if pub == "" {
		writeText(w, 404, "not found")
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	if kindLow == "primary" || kindLow == "poster" {
		s.handleCatalogPoster(w, r, pub, "")
		return
	}
	if kindLow == "backdrop" || kindLow == "thumb" {
		s.handleCatalogImage(w, r, pub, "backdrop")
		return
	}
	writeText(w, 404, "not found")
}

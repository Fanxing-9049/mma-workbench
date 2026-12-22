package server

import (
	"net/http"
	"sort"
	"strings"
)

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

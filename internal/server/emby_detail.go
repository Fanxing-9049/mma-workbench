package server

import (
	"net/http"
	"strings"
)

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

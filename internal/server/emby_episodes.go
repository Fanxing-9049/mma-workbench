package server

import (
	"net/http"
)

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

package server

import (
	"fmt"
	"mma/internal/emby"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type embySeriesGroup = emby.SeriesGroup

func embySeriesKeyOf(row map[string]any) string               { return emby.SeriesKeyOf(row) }
func embySeriesNameOf(row map[string]any) string              { return emby.SeriesNameOf(row) }
func embySeasonNo(row map[string]any) int                     { return emby.SeasonNo(row) }
func embySeasonName(season int) string                        { return emby.SeasonName(season) }
func embyGroupSeries(rows []map[string]any) []embySeriesGroup { return emby.GroupSeries(rows) }

func (s *Server) embyImageTag(row map[string]any) string {
	v := mapInt64Must(row, "poster_ver")
	if v == 0 {
		v = 1
	}
	return strconv.FormatInt(v, 10)
}

func (s *Server) embySeriesDTO(g embySeriesGroup, r *http.Request) map[string]any {
	rows := g.Rows
	sort.SliceStable(rows, func(i, j int) bool {
		si, sj := mapInt64Must(rows[i], "season_no"), mapInt64Must(rows[j], "season_no")
		if si == sj {
			return mapInt64Must(rows[i], "id") < mapInt64Must(rows[j], "id")
		}
		return si < sj
	})
	rep := rows[0]
	lib := mapStr(rep, "lib")
	key := embySeriesKeyOf(rep)
	sid := embySeriesID(lib, key)
	seasonMap, episodes := s.embyEpisodeUniq(rows)
	year, _ := mapInt64(rep, "year")
	sname := embySeriesNameOf(rep)
	out := map[string]any{
		"Name": sname, "SortName": sname,
		"Id": sid, "Type": "Series", "IsFolder": true, "ServerId": s.embyCompatServerID(),
		"LibraryId": "lib_" + catFirst(mapStr(rep, "lib_pid"), embyLibID(lib)),
		"Overview":  mapStr(rep, "overview"), "Genres": jsonStrArr(mapStr(rep, "genres")),
		"ProductionYear": year, "PremiereDate": embyDate(mapInt64Must(rep, "premiere_date")),
		"DateCreated": embyDateCreated(rep),
		"ChildCount":  len(seasonMap), "RecursiveItemCount": episodes,
		"ImageTags": map[string]any{"Primary": s.embyImageTag(rep)}, "BackdropImageTags": []string{},
		"UserData": map[string]any{"PlayedPercentage": 0, "UnplayedItemCount": 0, "Played": false},
	}
	return out
}

func embyDate(unix int64) string { return emby.Date(unix) }

func embyDateCreated(row map[string]any) string { return emby.DateCreated(row) }

func (s *Server) embySeasonDTO(row map[string]any, r *http.Request, count int64) map[string]any {
	lib := mapStr(row, "lib")
	key := embySeriesKeyOf(row)
	sid := embySeriesID(lib, key)
	season := embySeasonNo(row)
	name := embySeasonName(season)
	if count < 0 {
		count = mapInt64Must(row, "ec")
	}
	return map[string]any{
		"Name": name, "SortName": name,
		"Id": embySeasonID(lib, key, season), "Type": "Season", "IsFolder": true, "ServerId": s.embyCompatServerID(),
		"SeriesId": sid, "SeriesName": embySeriesNameOf(row), "IndexNumber": season,
		"ParentId": sid, "LibraryId": "lib_" + catFirst(mapStr(row, "lib_pid"), embyLibID(lib)),
		"Overview": mapStr(row, "overview"), "ProductionYear": mapInt64Must(row, "year"),
		"DateCreated": embyDateCreated(row),
		"ChildCount":  count, "RecursiveItemCount": count,
		"ImageTags": map[string]any{"Primary": s.embyImageTag(row)}, "BackdropImageTags": []string{},
		"UserData": map[string]any{"PlayedPercentage": 0, "Played": false},
	}
}

func (s *Server) embySeasonsForRows(rows []map[string]any, r *http.Request) []map[string]any {
	uniq, _ := s.embyEpisodeUniq(rows)
	acc := map[int]map[string]any{}
	order := []int{}
	for _, row := range rows {
		seen := map[int]bool{}
		files := s.catQueryMaps("select season_no, episode_no from media_file where item_id=? and episode_no>0", mapInt64Must(row, "id"))
		for _, f := range files {
			sn := embyFileSeason(row, f)
			if seen[sn] {
				continue
			}
			seen[sn] = true
			if cur, ok := acc[sn]; !ok {
				acc[sn] = row
				order = append(order, sn)
			} else if mapInt64Must(cur, "has_poster") == 0 && mapInt64Must(row, "has_poster") == 1 {
				acc[sn] = row
			}
		}
	}
	sort.Ints(order)
	out := []map[string]any{}
	for _, sn := range order {
		out = append(out, s.embySeasonDTO(acc[sn], r, int64(len(uniq[sn]))))
	}
	return out
}

func (s *Server) embyMovieUserData(row map[string]any, r *http.Request) map[string]any {
	out := map[string]any{"Played": false, "PlaybackPositionTicks": 0, "IsFavorite": false}
	c := s.catUsable()
	if c == nil {
		return out
	}
	itemID := mapInt64Must(row, "id")
	userKey := s.reqUserKey(r)
	var fav, played int64
	if udb := s.userDB(); udb != nil {
		_ = udb.QueryRow("select coalesce(favorite,0), coalesce(played,0) from item_user where item_id=? and user_key=?", itemID, userKey).Scan(&fav, &played)
		var pos int64
		_ = udb.QueryRow("select coalesce(max(position_ms),0) from play_progress where item_id=? and user_key=?", itemID, userKey).Scan(&pos)
		out["PlaybackPositionTicks"] = pos * 10000
	}
	out["Played"] = played == 1
	out["IsFavorite"] = fav == 1
	return out
}

func (s *Server) embyMovieDTO(row map[string]any, r *http.Request) map[string]any {
	lib := mapStr(row, "lib")
	year, _ := mapInt64(row, "year")
	return map[string]any{
		"Name": mapStr(row, "title"), "SortName": catFirst(mapStr(row, "sort_title"), mapStr(row, "title")),
		"Id": "mv_" + mapStr(row, "public_id"), "Type": "Movie", "MediaType": "Video", "ServerId": s.embyCompatServerID(),
		"LibraryId": "lib_" + catFirst(mapStr(row, "lib_pid"), embyLibID(lib)),
		"Overview":  mapStr(row, "overview"), "Genres": jsonStrArr(mapStr(row, "genres")),
		"ProductionYear": year, "PremiereDate": embyDate(mapInt64Must(row, "premiere_date")),
		"DateCreated":      embyDateCreated(row),
		"MediaSourceCount": mapInt64Must(row, "mc"),
		"ImageTags":        map[string]any{"Primary": s.embyImageTag(row)}, "BackdropImageTags": []string{},
		"UserData": s.embyMovieUserData(row, r),
	}
}

func (s *Server) embyEpisodeDTO(item map[string]any, file map[string]any, r *http.Request) map[string]any {
	return s.embyEpisodeDTOWithFiles(item, file, []embyEpisodeFile{{item: item, file: file}}, r)
}

func (s *Server) embyEpisodeDTOWithFiles(item map[string]any, file map[string]any, files []embyEpisodeFile, r *http.Request) map[string]any {
	pub := mapStr(item, "public_id")
	fid := mapInt64Must(file, "id")
	lib := mapStr(item, "lib")
	key := embySeriesKeyOf(item)
	sid := embySeriesID(lib, key)
	season := embyFileSeason(item, file)
	ep := int(mapInt64Must(file, "episode_no"))
	userKey := s.reqUserKey(r)
	ud := s.embyEpisodeUserDataFiles(files, userKey)
	if len(files) == 0 {
		files = []embyEpisodeFile{{item: item, file: file}}
	}
	name := catalogFileLabel(file, true)
	if name == "" || name == "默认" {
		name = fmt.Sprintf("Episode %d", ep)
	}
	return map[string]any{
		"Name": name, "SortName": fmt.Sprintf("%04d", ep),
		"Id": "ep_" + pub + "_" + strconv.FormatInt(fid, 10), "Type": "Episode", "MediaType": "Video", "ServerId": s.embyCompatServerID(),
		"SeriesId": sid, "SeriesName": embySeriesNameOf(item), "SeasonId": embySeasonID(lib, key, season),
		"SeasonName": embySeasonName(season), "IndexNumber": ep, "ParentIndexNumber": season,
		"ParentId": embySeasonID(lib, key, season), "LibraryId": "lib_" + catFirst(mapStr(item, "lib_pid"), embyLibID(lib)),
		"Overview": mapStr(item, "overview"), "ProductionYear": mapInt64Must(item, "year"),
		"DateCreated":      embyDateCreated(item),
		"MediaSourceCount": len(files), "LocationType": "FileSystem",
		"Container": strings.TrimPrefix(filepath.Ext(mapStr(file, "host_path")), "."),
		"Size":      mapInt64Must(file, "size"),
		"Path":      mapStr(file, "host_path"),
		"ImageTags": map[string]any{"Primary": s.embyImageTag(item)}, "BackdropImageTags": []string{},
		"UserData": ud,
	}
}

func (s *Server) embyEpisodeUserDataFiles(files []embyEpisodeFile, userKey string) map[string]any {
	out := map[string]any{"Played": false, "PlaybackPositionTicks": 0, "IsFavorite": false}
	if len(files) == 0 {
		return out
	}
	c := s.catUsable()
	if c == nil {
		return out
	}
	udb := s.userDB()
	if udb == nil {
		return out
	}
	played, fav := false, false
	var maxPos int64
	for _, ef := range files {
		itemID := mapInt64Must(ef.item, "id")
		fid := mapInt64Must(ef.file, "id")
		var p, f int64
		_ = udb.QueryRow("select coalesce(played,0), coalesce(favorite,0) from media_user where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey).Scan(&p, &f)
		if p == 1 {
			played = true
		}
		if f == 1 {
			fav = true
		}
		var pos int64
		_ = udb.QueryRow("select coalesce(position_ms,0) from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey).Scan(&pos)
		if pos > maxPos {
			maxPos = pos
		}
	}
	out["Played"] = played
	out["IsFavorite"] = fav
	out["PlaybackPositionTicks"] = maxPos * 10000
	return out
}

func (s *Server) embyEpisodesForItem(item map[string]any, r *http.Request) []map[string]any {
	return s.embyEpisodesForRows(r, []map[string]any{item})
}

func embyPage(items []map[string]any, start, limit int) map[string]any {
	return emby.Page(items, start, limit)
}

// embyTypesUnsupported reports IncludeItemTypes values MMA never returns
// (BoxSet/Playlist/Audio/...). Emby Web queries these on home; answering them
// directly avoids a full-catalog scan for an empty result.

func embyTypesUnsupported(types string) bool { return emby.TypesUnsupported(types) }

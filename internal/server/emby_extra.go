package server

import (
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// embyCounts implements GET /emby/Items/Counts.
func (s *Server) embyCounts(w http.ResponseWriter, r *http.Request) {
	c := s.catUsable()
	if c == nil || c.db == nil {
		writeJSON(w, 200, map[string]any{"MovieCount": 0, "SeriesCount": 0, "EpisodeCount": 0})
		return
	}
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	var args []any
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	base := `from item i join library l on l.id=i.library_id
		left join (select item_id, sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
		where ` + strings.Join(where, " and ")
	movies, series, episodes := 0, 0, 0
	if rs := c.queryMaps("select coalesce(sum(case when coalesce(m.ec,0)=0 then 1 else 0 end),0) as movies, count(distinct case when coalesce(m.ec,0)>0 then i.library_id||'|'||coalesce(i.series_key, i.public_id) end) as series "+base, args...); len(rs) > 0 {
		movies = int(mapInt64Must(rs[0], "movies"))
		series = int(mapInt64Must(rs[0], "series"))
	}
	if rs := c.queryMaps(`select count(*) as n from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
		where mf.episode_no>0 and `+strings.Join(where, " and "), args...); len(rs) > 0 {
		episodes = int(mapInt64Must(rs[0], "n"))
	}
	writeJSON(w, 200, map[string]any{
		"MovieCount": movies, "SeriesCount": series, "EpisodeCount": episodes,
		"ArtistCount": 0, "AlbumCount": 0, "SongCount": 0, "BoxSetCount": 0, "BookCount": 0, "ItemCount": movies + series + episodes,
	})
}

func (s *Server) embyFilterLibName(r *http.Request) string {
	parent := r.URL.Query().Get("ParentId")
	if strings.HasPrefix(parent, "lib_") {
		return s.embyLibNameByPublicID(strings.TrimPrefix(parent, "lib_"))
	}
	return ""
}

// embyGenres implements GET /emby/Genres.
func (s *Server) embyGenres(w http.ResponseWriter, r *http.Request) {
	rows := s.embyQueryRows(r, s.embyFilterLibName(r), "", "", "i.sort_title, i.id")
	seen := map[string]bool{}
	for _, row := range rows {
		for _, g := range jsonStrArr(mapStr(row, "genres")) {
			g = strings.TrimSpace(g)
			if g != "" {
				seen[g] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for g := range seen {
		names = append(names, g)
	}
	sort.Strings(names)
	items := make([]map[string]any, 0, len(names))
	for _, g := range names {
		items = append(items, map[string]any{
			"Name": g, "Id": g, "Type": "Genre", "IsFolder": true,
			"ServerId": s.embyCompatServerID(),
		})
	}
	start := parseLimit(r.URL.Query().Get("StartIndex"), 0)
	if start < 0 {
		start = 0
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 0)
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	writeJSON(w, 200, embyPage(items, start, limit))
}

// embyFilters implements GET /emby/Items/Filters and /emby/Items/Filters2.
func (s *Server) embyFilters(w http.ResponseWriter, r *http.Request, filters2 bool) {
	rows := s.embyQueryRows(r, s.embyFilterLibName(r), "", "", "i.sort_title, i.id")
	genres := map[string]bool{}
	years := map[string]bool{}
	for _, row := range rows {
		for _, g := range jsonStrArr(mapStr(row, "genres")) {
			if g = strings.TrimSpace(g); g != "" {
				genres[g] = true
			}
		}
		if y := mapInt64Must(row, "year"); y > 0 {
			years[strconv.FormatInt(y, 10)] = true
		}
	}
	genreNames := make([]string, 0, len(genres))
	for g := range genres {
		genreNames = append(genreNames, g)
	}
	sort.Strings(genreNames)
	yearNames := make([]string, 0, len(years))
	for y := range years {
		yearNames = append(yearNames, y)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(yearNames)))
	out := map[string]any{
		"Genres": genreNames, "Tags": []string{}, "OfficialRatings": []string{},
		"Years": yearNames, "StudioIds": []string{}, "Artists": []string{},
	}
	if filters2 {
		out["QueryFilters"] = map[string]any{
			"Genres": []map[string]any{}, "Tags": []string{}, "Years": []map[string]any{},
			"OfficialRatings": []string{}, "StudioIds": []string{}, "Artists": []string{},
			"AudioLanguages": []string{}, "SubtitleLanguages": []string{},
		}
	}
	writeJSON(w, 200, out)
}

// embyVirtualFolders implements GET /emby/Library/VirtualFolders.
func (s *Server) embyVirtualFolders(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	libs := s.filteredLibraries(r)
	out := []map[string]any{}
	for _, l := range libs {
		pid := s.embyLibPublicID(l.Name)
		if pid == "" {
			pid = embyLibID(l.Name)
		}
		out = append(out, map[string]any{
			"Name": l.Name, "Id": "lib_" + pid, "Guid": "",
			"CollectionType": s.embyLibCollectionType(l.Name),
			"Locations":      []string{l.Path},
			"ItemId":         "lib_" + pid,
			"LibraryOptions": map[string]any{"Enabled": true, "EnableRealtimeMonitor": false},
		})
	}
	writeJSON(w, 200, out)
}

// embyDisplayPreferences implements GET /emby/DisplayPreferences/{id}.
func (s *Server) embyDisplayPreferences(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	id := strings.Trim(rest, "/")
	if id == "" {
		id = r.URL.Query().Get("Id")
	}
	prefs := map[string]any{
		"Id": id, "ViewType": "", "SortBy": "SortName", "SortOrder": "Ascending",
		"RememberIndexing": false, "PrimaryImageHeight": 220, "PrimaryImageWidth": 155,
		"ScrollDirection": "Horizontal", "ShowBackdrop": true, "ShowSidebar": true,
		"CustomPrefs": map[string]any{},
	}
	if r.URL.Query().Get("Client") != "" {
		prefs["Client"] = r.URL.Query().Get("Client")
	}
	writeJSON(w, 200, prefs)
}

// embySubtitleStreams returns Emby MediaStream entries for subtitle files
// registered against a media_file id.
func (s *Server) embySubtitleStreams(fid int64, embyID string, tok string) []map[string]any {
	rows := s.catQueryMaps(`select s.rel_path, s.lang, s.label, s.format
		from subtitle s where s.media_file_id=? order by s.rel_path`, fid)
	if len(rows) == 0 {
		return nil
	}
	out := []map[string]any{}
	for i, row := range rows {
		rel := mapStr(row, "rel_path")
		codec := strings.ToLower(mapStr(row, "format"))
		if codec == "" {
			codec = strings.TrimPrefix(strings.ToLower(filepath.Ext(rel)), ".")
		}
		if codec != "vtt" && codec != "ass" && codec != "ssa" {
			codec = "srt"
		}
		url := "/emby/Videos/" + embyID + "/" + strconv.FormatInt(fid, 10) + "/Subtitles/" + strconv.Itoa(i) + "/Stream.vtt"
		if tok != "" {
			url += "?api_key=" + tok
		}
		lang := mapStr(row, "lang")
		if lang == "" {
			lang = "chi"
		}
		disp := mapStr(row, "label")
		if disp == "" {
			disp = rel
		}
		out = append(out, map[string]any{
			"Type": "Subtitle", "Index": 2 + i, "Codec": codec, "Language": lang,
			"DisplayTitle": disp, "IsExternal": true,
			"DeliveryUrl": url,
			"IsDefault":   i == 0, "IsForced": false,
		})
	}
	return out
}

// embySubtitleVTT serves /emby/Videos/{id}/{mediaSourceId}/Subtitles/{index}/Stream.vtt
func (s *Server) embySubtitleVTT(w http.ResponseWriter, r *http.Request, embyID, fidStr, idxStr string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	fid, _ := strconv.ParseInt(fidStr, 10, 64)
	idx, _ := strconv.Atoi(idxStr)
	if fid <= 0 || idx < 0 {
		writeText(w, 404, "not found")
		return
	}
	// Check item ACL when the Emby id resolves to a catalog item.
	if strings.HasPrefix(embyID, "mv_") {
		if s.denyItemAccess(w, r, strings.TrimPrefix(embyID, "mv_"), false) {
			return
		}
	}
	rows := s.catQueryMaps(`select s.rel_path, mf.host_path from subtitle s join media_file mf on mf.id=s.media_file_id
		where s.media_file_id=? order by s.rel_path limit 1 offset ?`, fid, idx)
	if len(rows) == 0 {
		writeText(w, 404, "not found")
		return
	}
	subPath := filepath.Join(filepath.Dir(mapStr(rows[0], "host_path")), mapStr(rows[0], "rel_path"))
	vtt, err := subtitleToVTT(subPath)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(vtt)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(vtt)
	}
}

// embySubtitleIndex parses "{mediaSourceId}/Subtitles/{index}/Stream.vtt" style
// tails after the /Videos/{id}/ prefix. Returns ok=false when the tail is not a
// subtitle stream request.

// embySimilarRows returns items of the same kind sharing genres with seed,

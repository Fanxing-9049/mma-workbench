package server

import (
	"encoding/base64"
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
func embySubtitleIndex(tail string) (fidStr, idxStr string, ok bool) {
	parts := strings.Split(strings.Trim(tail, "/"), "/")
	if len(parts) != 4 || !strings.EqualFold(parts[1], "Subtitles") || !strings.EqualFold(parts[3], "Stream.vtt") {
		return "", "", false
	}
	return parts[0], parts[2], true
}

// embySimilarRows returns items of the same kind sharing genres with seed,
// ranked by genre overlap then year proximity. The result never includes seed.
func (s *Server) embySimilarRows(r *http.Request, seed map[string]any, limit int) []map[string]any {
	if limit <= 0 {
		limit = 12
	}
	if limit > 50 {
		limit = 50
	}
	seedGenres := map[string]bool{}
	for _, g := range jsonStrArr(mapStr(seed, "genres")) {
		if g = strings.ToLower(strings.TrimSpace(g)); g != "" {
			seedGenres[g] = true
		}
	}
	seedID := mapInt64Must(seed, "id")
	seedYear := mapInt64Must(seed, "year")
	seedSeries := strings.TrimSpace(mapStr(seed, "series_key"))
	isSeries := mapInt64Must(seed, "ec") > 0
	rows := s.embyQueryRows(r, "", "", "", "i.sort_title, i.id")
	type cand struct {
		row   map[string]any
		score int
		dy    int64
	}
	cands := make([]cand, 0, 64)
	for _, row := range rows {
		if mapInt64Must(row, "id") == seedID {
			continue
		}
		if (mapInt64Must(row, "ec") > 0) != isSeries {
			continue
		}
		if isSeries && seedSeries != "" && strings.TrimSpace(mapStr(row, "series_key")) == seedSeries {
			continue
		}
		score := 0
		for _, g := range jsonStrArr(mapStr(row, "genres")) {
			if seedGenres[strings.ToLower(strings.TrimSpace(g))] {
				score++
			}
		}
		y := mapInt64Must(row, "year")
		dy := int64(0)
		if seedYear > 0 && y > 0 {
			dy = y - seedYear
			if dy < 0 {
				dy = -dy
			}
		}
		if score == 0 {
			if seedYear == 0 || y == 0 || dy > 1 {
				continue
			}
			score = 0
		}
		cands = append(cands, cand{row: row, score: score, dy: dy})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if cands[i].dy != cands[j].dy {
			return cands[i].dy < cands[j].dy
		}
		ti, tj := strings.ToLower(mapStr(cands[i].row, "sort_title")), strings.ToLower(mapStr(cands[j].row, "sort_title"))
		if ti != tj {
			return ti < tj
		}
		return mapInt64Must(cands[i].row, "id") < mapInt64Must(cands[j].row, "id")
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	out := make([]map[string]any, 0, len(cands))
	for _, c := range cands {
		if isSeries {
			out = append(out, s.embySeriesDTO(embySeriesGroup{rows: []map[string]any{c.row}}, r))
		} else {
			out = append(out, s.embyMovieDTO(c.row, r))
		}
	}
	return out
}

// embySimilar implements GET /emby/Items/{id}/Similar.
func (s *Server) embySimilar(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	pub, _, ok := embyResolveActionItem(id)
	if !ok {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	seed := s.embyRowByPublic(pub)
	if seed == nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	q := r.URL.Query()
	start := parseLimit(q.Get("StartIndex"), 0)
	if start < 0 {
		start = 0
	}
	limit := parseLimit(catFirst(q.Get("Limit"), q.Get("ItemLimit")), 12)
	if limit <= 0 {
		limit = 12
	}
	if limit > 50 {
		limit = 50
	}
	all := s.embySimilarRows(r, seed, 50)
	writeJSON(w, 200, embyPage(all, start, limit))
}

// embyRecommendations implements GET /emby/Movies/Recommendations.
func (s *Server) embyRecommendations(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	c := s.catUsable()
	if c == nil || c.db == nil {
		writeJSON(w, 200, []any{})
		return
	}
	q := r.URL.Query()
	parent := q.Get("ParentId")
	libName := ""
	if strings.HasPrefix(parent, "lib_") {
		libName = s.embyLibNameByPublicID(strings.TrimPrefix(parent, "lib_"))
	}
	limit := parseLimit(catFirst(q.Get("ItemLimit"), q.Get("Limit")), 12)
	if limit <= 0 {
		limit = 12
	}
	if limit > 50 {
		limit = 50
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	cand := map[int64]int64{}
	for _, r := range s.userQueryMaps(`select item_id, max(updated_at) as u from play_progress where user_key=? group by item_id`, userKey) {
		cand[mapInt64Must(r, "item_id")] = mapInt64Must(r, "u")
	}
	for _, r := range s.userQueryMaps(`select item_id, updated_at from item_user where user_key=? and played=1`, userKey) {
		id := mapInt64Must(r, "item_id")
		if ts := mapInt64Must(r, "updated_at"); ts > cand[id] {
			cand[id] = ts
		}
	}
	ids := make([]int64, 0, len(cand))
	for id := range cand {
		ids = append(ids, id)
	}
	rowsByID := s.catItemRowsByIDs(ids)
	var seedPub string
	var bestTS, bestDate, bestID int64
	for id, ts := range cand {
		it := rowsByID[id]
		if it == nil || mapInt64Must(it, "ec") > 0 {
			continue
		}
		lib := mapStr(it, "lib")
		if libName != "" && lib != libName {
			continue
		}
		if !libAllowed(allowed, lib) {
			continue
		}
		date := mapInt64Must(it, "date_created")
		if seedPub == "" || ts > bestTS || (ts == bestTS && (date > bestDate || (date == bestDate && id > bestID))) {
			seedPub, bestTS, bestDate, bestID = mapStr(it, "public_id"), ts, date, id
		}
	}
	rows := []map[string]any{}
	if seedPub != "" {
		rows = append(rows, map[string]any{"pub": seedPub})
	}
	if len(rows) == 0 {
		// No watch history yet: seed with the most recently added movie.
		w2 := []string{"i.deleted_at=0", "l.enabled=1", "coalesce(m.ec,0)=0"}
		var a2 []any
		if libName != "" {
			w2 = append(w2, "l.name=?")
			a2 = append(a2, libName)
		}
		w2, a2 = appendAllowedLibFilter(w2, a2, "l.name", s.allowedLibraries(r))
		rows = c.queryMaps(`select i.public_id as pub from item i join library l on l.id=i.library_id
			left join (select item_id, sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
			where `+strings.Join(w2, " and ")+` order by i.date_created desc, i.id desc limit 1`, a2...)
	}
	if len(rows) == 0 {
		writeJSON(w, 200, []any{})
		return
	}
	seed := s.embyRowByPublic(mapStr(rows[0], "pub"))
	if seed == nil {
		writeJSON(w, 200, []any{})
		return
	}
	items := s.embySimilarRows(r, seed, limit)
	writeJSON(w, 200, []any{map[string]any{
		"BaselineItemName":   mapStr(seed, "title"),
		"CategoryId":         1,
		"RecommendationType": "SimilarToRecentlyPlayed",
		"Items":              items,
	}})
}

func embyPersonID(name string) string {
	return "person-" + base64.RawURLEncoding.EncodeToString([]byte(name))
}

func embyPersonName(id string) string {
	if !strings.HasPrefix(id, "person-") {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "person-"))
	if err != nil {
		return ""
	}
	return string(b)
}

func embyPersonJunk(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "未知演员" {
		return true
	}
	for _, p := range []string{"▼", "▲", "※", "その他"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// embyPersonAvatarMap returns canonical_name -> avatar_path from the MDC DB.
func (s *Server) embyPersonAvatarMap() map[string]string {
	out := map[string]string{}
	db, err := s.mdcDB()
	if err != nil || db == nil {
		return out
	}
	rows, err := queryMaps(db, "select canonical_name, avatar_path from actress_profile where coalesce(avatar_path,'')<>''")
	if err != nil {
		return out
	}
	for _, x := range rows {
		out[mapStr(x, "canonical_name")] = mapStr(x, "avatar_path")
	}
	return out
}

// embyPersonsList implements GET /emby/Persons.
func (s *Server) embyPersonsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("SearchTerm"))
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
	c := s.catUsable()
	if c == nil || c.db == nil {
		writeJSON(w, 200, embyPage([]map[string]any{}, start, limit))
		return
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "je.value<>''"}
	var args []any
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	if term != "" {
		where = append(where, "je.value like ?")
		args = append(args, "%"+strings.NewReplacer("%", "", "_", "").Replace(term)+"%")
	}
	rows := c.queryMaps(`select je.value as name, count(*) as c from item i join library l on l.id=i.library_id,
		json_each(case when json_valid(i.actors) then i.actors else '[]' end) je
		where `+strings.Join(where, " and ")+` group by je.value order by c desc, je.value asc`, args...)
	avatars := s.embyPersonAvatarMap()
	all := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name := strings.TrimSpace(mapStr(row, "name"))
		if embyPersonJunk(name) {
			continue
		}
		dto := map[string]any{
			"Name": name, "Id": embyPersonID(name), "Type": "Person", "ServerId": s.embyCompatServerID(),
			"IsFolder": true, "MovieCount": mapInt64Must(row, "c"), "SeriesCount": 0,
			"Overview": "", "PrimaryImageAspectRatio": 2.0 / 3,
			"ImageTags": map[string]any{}, "BackdropImageTags": []string{},
			"UserData": map[string]any{"Played": false, "IsFavorite": false},
		}
		if av := avatars[name]; av != "" {
			dto["ImageTags"] = map[string]any{"Primary": strconv.FormatInt(int64(len(av)), 16)}
		}
		all = append(all, dto)
	}
	writeJSON(w, 200, embyPage(all, start, limit))
}

// embyPersonDetail implements GET /emby/Persons/{id}.
func (s *Server) embyPersonDetail(w http.ResponseWriter, r *http.Request, id string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	name := embyPersonName(id)
	if name == "" || embyPersonJunk(name) {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	c := s.catUsable()
	movies, series, episodes := 0, 0, 0
	if c != nil && c.db != nil {
		where := []string{"i.deleted_at=0", "l.enabled=1", "je.value=?"}
		args := []any{name}
		where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
		base := `from item i join library l on l.id=i.library_id,
			json_each(case when json_valid(i.actors) then i.actors else '[]' end) je
			left join (select item_id, sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
			where ` + strings.Join(where, " and ")
		if rs := c.queryMaps(`select coalesce(sum(case when coalesce(m.ec,0)=0 then 1 else 0 end),0) as movies,
			count(distinct case when coalesce(m.ec,0)>0 then i.library_id||'|'||coalesce(i.series_key,i.public_id) end) as series `+base, args...); len(rs) > 0 {
			movies = int(mapInt64Must(rs[0], "movies"))
			series = int(mapInt64Must(rs[0], "series"))
		}
		if rs := c.queryMaps(`select count(*) as n from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id,
			json_each(case when json_valid(i.actors) then i.actors else '[]' end) je
			where mf.episode_no>0 and `+strings.Join(where, " and "), args...); len(rs) > 0 {
			episodes = int(mapInt64Must(rs[0], "n"))
		}
	}
	dto := map[string]any{
		"Name": name, "Id": id, "Type": "Person", "ServerId": s.embyCompatServerID(),
		"MovieCount": movies, "SeriesCount": series, "EpisodeCount": episodes,
		"Overview": "", "PrimaryImageAspectRatio": 2.0 / 3,
		"ImageTags": map[string]any{}, "BackdropImageTags": []string{},
		"UserData": map[string]any{"Played": false, "IsFavorite": false},
	}
	if av := s.embyPersonAvatarMap()[name]; av != "" {
		dto["ImageTags"] = map[string]any{"Primary": strconv.FormatInt(int64(len(av)), 16)}
	}
	writeJSON(w, 200, dto)
}

// embyPersonImage serves an actress avatar for /emby/Persons/{id}/Images/Primary.
func (s *Server) embyPersonImage(w http.ResponseWriter, r *http.Request, id string) {
	name := embyPersonName(id)
	if name == "" {
		writeText(w, 404, "not found")
		return
	}
	av := s.embyPersonAvatarMap()[name]
	if av == "" {
		writeText(w, 404, "not found")
		return
	}
	hp := filepath.Join(s.cfg.ActorPhotos, filepath.Base(av))
	if !fileExists(hp) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, hp)
}

// embyPersonsRoute dispatches /emby/Persons[...].
func (s *Server) embyPersonsRoute(w http.ResponseWriter, r *http.Request, rest string) {
	rest = strings.Trim(rest, "/")
	if rest == "" {
		s.embyPersonsList(w, r)
		return
	}
	parts := strings.Split(rest, "/")
	id := parts[0]
	if len(parts) >= 3 && strings.EqualFold(parts[1], "Images") {
		s.embyPersonImage(w, r, id)
		return
	}
	s.embyPersonDetail(w, r, id)
}

// embySearchHints implements GET /emby/Search/Hints.
func (s *Server) embySearchHints(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("SearchTerm"))
	limit := parseLimit(q.Get("Limit"), 20)
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	hints := []map[string]any{}
	if term == "" {
		writeJSON(w, 200, map[string]any{"SearchHints": hints, "TotalRecordCount": 0})
		return
	}
	rows := s.embyQueryRows(r, "", term, "", "i.sort_title, i.id")
	for _, row := range rows {
		if mapInt64Must(row, "ec") == 0 {
			hints = append(hints, map[string]any{
				"Name": mapStr(row, "title"), "Id": "mv_" + mapStr(row, "public_id"), "Type": "Movie", "MediaType": "Video",
				"ProductionYear": mapInt64Must(row, "year"), "ImageTag": s.embyImageTag(row),
				"PrimaryImageAspectRatio": 2.0 / 3, "ServerId": s.embyCompatServerID(),
			})
			if len(hints) >= limit {
				break
			}
		}
	}
	if len(hints) < limit {
		for _, g := range embyGroupSeries(rows) {
			dto := s.embySeriesDTO(g, r)
			hints = append(hints, map[string]any{
				"Name": dto["Name"], "Id": dto["Id"], "Type": "Series", "MediaType": "Video",
				"ProductionYear": dto["ProductionYear"], "ImageTag": s.embyImageTag(g.rows[0]),
				"PrimaryImageAspectRatio": 2.0 / 3, "ServerId": s.embyCompatServerID(),
			})
			if len(hints) >= limit {
				break
			}
		}
	}
	if len(hints) < limit {
		avatars := s.embyPersonAvatarMap()
		seen := map[string]bool{}
		for _, row := range rows {
			for _, name := range jsonStrArr(mapStr(row, "actors")) {
				name = strings.TrimSpace(name)
				if name == "" || embyPersonJunk(name) || seen[name] || !strings.Contains(strings.ToLower(name), strings.ToLower(term)) {
					continue
				}
				seen[name] = true
				h := map[string]any{"Name": name, "Id": embyPersonID(name), "Type": "Person", "MediaType": "Video",
					"ServerId": s.embyCompatServerID(), "PrimaryImageAspectRatio": 2.0 / 3}
				if avatars[name] != "" {
					h["ImageTag"] = strconv.FormatInt(int64(len(avatars[name])), 16)
				}
				hints = append(hints, h)
				if len(hints) >= limit {
					break
				}
			}
			if len(hints) >= limit {
				break
			}
		}
	}
	writeJSON(w, 200, map[string]any{"SearchHints": hints, "TotalRecordCount": len(hints)})
}

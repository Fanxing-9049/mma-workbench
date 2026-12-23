package server

import (
	"mma/internal/store"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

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
		writeErr(w, 404, "not found")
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
	hp := filepath.Join(s.cfgSnap().ActorPhotos, filepath.Base(av))
	if !store.FileExists(hp) {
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
				"ProductionYear": dto["ProductionYear"], "ImageTag": s.embyImageTag(g.Rows[0]),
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

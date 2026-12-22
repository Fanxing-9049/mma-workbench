package server

import (
	"mma/internal/userdata"
	"net/http"
	"sort"
	"strings"
)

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
			out = append(out, s.embySeriesDTO(embySeriesGroup{Rows: []map[string]any{c.row}}, r))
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
		writeErr(w, 404, "not found")
		return
	}
	seed := s.embyRowByPublic(pub)
	if seed == nil {
		writeErr(w, 404, "not found")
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
		if !userdata.LibAllowed(allowed, lib) {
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

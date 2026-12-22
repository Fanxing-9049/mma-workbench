package server

import (
	"net/http"
	"sort"
	"strings"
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
			if len(g.Rows) > 0 {
				rep = g.Rows[0]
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

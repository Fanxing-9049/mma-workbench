package server

import (
	"net/http"
	"strings"
)

func (s *Server) embyUsersRoute(w http.ResponseWriter, r *http.Request, rest string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeErr(w, 404, "not found")
		return
	}
	uid := parts[0]
	if strings.EqualFold(uid, "Me") {
		if u := currentAuthUser(r); u != nil {
			uid = u.ID
		}
	}
	if len(parts) == 1 {
		u := currentAuthUser(r)
		if u == nil || (u.ID != uid && !u.IsAdmin && !u.IsOwner) {
			writeErr(w, 404, "not found")
			return
		}
		writeJSON(w, 200, s.embyUserDTO(u))
		return
	}
	sub := strings.Join(parts[1:], "/")
	subL := strings.ToLower(sub)
	switch {
	case subL == "views":
		s.embyViews(w, r)
	case subL == "items":
		s.embyItemsList(w, r, "")
	case subL == "items/latest":
		s.embyLatest(w, r)
	case subL == "items/resume":
		s.embyResume(w, r)
	case subL == "items/nextup":
		s.embyNextUp(w, r)
	case subL == "groupingoptions":
		writeJSON(w, 200, []any{})
	case strings.HasPrefix(subL, "items/"):
		s.embyItemsRoute(w, r, sub[len("Items/"):])
	case subL == "favoriteitems":
		s.embyFavoriteItems(w, r)
	case strings.HasPrefix(subL, "playeditems/"):
		act := "played"
		if r.Method == http.MethodDelete {
			act = "unplayed"
		}
		s.embyUserItemAction(w, r, sub[len("PlayedItems/"):], act)
	case strings.HasPrefix(subL, "favoriteitems/"):
		act := "favorite"
		if r.Method == http.MethodDelete {
			act = "unfavorite"
		}
		s.embyUserItemAction(w, r, sub[len("FavoriteItems/"):], act)
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) embyViews(w http.ResponseWriter, r *http.Request) {
	c := s.catUsable()
	libs := s.filteredLibraries(r)
	out := []map[string]any{}
	for _, l := range libs {
		pid := ""
		if c != nil {
			if rows := c.queryMaps("select public_id from library where name=? limit 1", l.Name); len(rows) > 0 {
				pid = mapStr(rows[0], "public_id")
			}
		}
		if pid == "" {
			pid = embyLibID(l.Name)
		}
		out = append(out, map[string]any{
			"Name": l.Name, "Id": "lib_" + pid, "Guid": "",
			"Type": "CollectionFolder", "CollectionType": s.embyLibCollectionType(l.Name),
			"ServerId": s.embyCompatServerID(), "ImageTags": map[string]any{}, "BackdropImageTags": []string{},
		})
	}
	writeJSON(w, 200, map[string]any{"Items": out, "TotalRecordCount": len(out), "StartIndex": 0, "HasMore": false})
}

// embyLibCollectionType resolves a library's CollectionType ("tvshows"/"movies"/"").
// The classification requires an aggregate over item+media_file, so it is
// computed for all libraries in one grouped query and cached for 5 minutes;
// previously every /Views call ran one heavy aggregate per library.

func (s *Server) embyLibCollectionType(name string) string {
	if m, ok := s.embyCache.CachedLibTypes(); ok {
		if t, ok := m[name]; ok {
			return t
		}
		return "movies"
	}
	m := map[string]string{}
	rows := s.catQueryMaps(`select l.name as name,
		coalesce(sum(case when coalesce(m.ec,0)>0 then 1 else 0 end),0) as sc,
		coalesce(sum(case when coalesce(m.ec,0)=0 then 1 else 0 end),0) as mc
		from item i join library l on l.id=i.library_id
		left join (select item_id, sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
		where i.deleted_at=0 and l.enabled=1 group by l.name`)
	for _, row := range rows {
		sc, mc := mapInt64Must(row, "sc"), mapInt64Must(row, "mc")
		t := "movies"
		if sc > 0 && mc == 0 {
			t = "tvshows"
		} else if sc > 0 && mc > 0 {
			t = ""
		}
		m[mapStr(row, "name")] = t
	}
	s.embyCache.SetLibTypes(m)
	if t, ok := m[name]; ok {
		return t
	}
	return "movies"
}

func (s *Server) embyLibNameByPublicID(pid string) string {
	c := s.catUsable()
	if c == nil || pid == "" {
		return ""
	}
	if rows := c.queryMaps("select name from library where public_id=? limit 1", pid); len(rows) > 0 {
		return mapStr(rows[0], "name")
	}
	return ""
}

func (s *Server) embyLibPublicID(name string) string {
	c := s.catUsable()
	if c == nil || name == "" {
		return ""
	}
	if rows := c.queryMaps("select public_id from library where name=? limit 1", name); len(rows) > 0 {
		return mapStr(rows[0], "public_id")
	}
	return ""
}

func (s *Server) embyUsersRoutePlaceholder() {}

package server

import (
	"mma/internal/userdata"
	"net/http"
	"strconv"
	"strings"
)

func embyResolveActionItem(id string) (pub string, fid int64, ok bool) {
	switch {
	case strings.HasPrefix(id, "ep_"):
		pub, fid, ok = embyParseEpisodeID(id)
		return pub, fid, ok && pub != ""
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
		return pub, 0, pub != ""
	default:
		return id, 0, id != ""
	}
}

func (s *Server) embyUserItemAction(w http.ResponseWriter, r *http.Request, id, act string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		writeErr(w, 405, "method not allowed")
		return
	}
	userKey := s.reqUserKey(r)
	if strings.HasPrefix(id, "ep_") {
		pub, fid, ok := embyParseEpisodeID(id)
		if !ok {
			writeErr(w, 404, "not found")
			return
		}
		if s.denyItemAccess(w, r, pub, false) {
			return
		}
		all, _ := s.embyEpisodeFilesForID(r, pub, fid)
		if len(all) == 0 {
			writeErr(w, 404, "not found")
			return
		}
		seen := map[string]bool{}
		for _, ef := range all {
			epub := mapStr(ef.item, "public_id")
			efid := mapInt64Must(ef.file, "id")
			key := epub + ":" + strconv.FormatInt(efid, 10)
			if seen[key] {
				continue
			}
			seen[key] = true
			if !s.itemAccessAllowed(r, epub, false) {
				continue
			}
			s.catalogAction(epub, act, efid, userKey)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "action": act, "id": id})
		return
	}
	pub, fid, ok := embyResolveActionItem(id)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	if !s.catalogAction(pub, act, fid, userKey) {
		writeErr(w, 404, "not found")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "action": act, "id": id})
}

func (s *Server) embyFavoriteItems(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	c := s.catUsable()
	items := []map[string]any{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	allowed := s.allowedLibraries(r)
	favs := s.userQueryMaps(`select item_id from item_user where user_key=? and favorite=1 order by updated_at desc`, s.reqUserKey(r))
	ids := make([]int64, 0, len(favs))
	for _, fr := range favs {
		ids = append(ids, mapInt64Must(fr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	for _, fr := range favs {
		it := rowsByID[mapInt64Must(fr, "item_id")]
		if it == nil || !userdata.LibAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		if mapInt64Must(row, "ec") > 0 {
			items = append(items, s.embySeriesDTO(embySeriesGroup{Rows: []map[string]any{row}}, r))
		} else {
			items = append(items, s.embyMovieDTO(row, r))
		}
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

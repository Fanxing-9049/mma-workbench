package server

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *Server) embySessionProgress(w http.ResponseWriter, r *http.Request, ep string) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	m, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	get := func(keys ...string) any {
		for _, k := range keys {
			if v, ok := m[k]; ok && v != nil {
				return v
			}
		}
		return nil
	}
	itemID := strings.TrimSpace(fmt.Sprint(catFirst(fmt.Sprint(get("ItemId", "itemId")), "")))
	if itemID == "<nil>" {
		itemID = ""
	}
	ticks := int64(0)
	switch v := get("PositionTicks", "positionTicks").(type) {
	case float64:
		ticks = int64(v)
	case int64:
		ticks = v
	case string:
		ticks, _ = strconv.ParseInt(v, 10, 64)
	}
	ms := strings.TrimSpace(fmt.Sprint(get("MediaSourceId", "mediaSourceId")))
	if ms == "<nil>" {
		ms = ""
	}
	pub, ver := "", ""
	if strings.HasPrefix(itemID, "ep_") {
		p, fid, ok := embyParseEpisodeID(itemID)
		if !ok || p == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if s.denyItemAccess(w, r, p, true) {
			return
		}
		all, _ := s.embyEpisodeFilesForID(r, p, fid)
		if len(all) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		target := all[0]
		if ms != "" {
			if want, _ := strconv.ParseInt(ms, 10, 64); want > 0 {
				for _, ef := range all {
					if mapInt64Must(ef.file, "id") == want {
						target = ef
						break
					}
				}
			}
		}
		if !s.itemAccessAllowed(r, mapStr(target.item, "public_id"), true) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		pub = mapStr(target.item, "public_id")
		ver = filepath.Base(mapStr(target.file, "host_path"))
	} else if strings.HasPrefix(itemID, "mv_") {
		pub = strings.TrimPrefix(itemID, "mv_")
		if !s.itemAccessAllowed(r, pub, true) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		row := s.embyRowByPublic(pub)
		if row == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var host string
		if ms != "" {
			if fid, _ := strconv.ParseInt(ms, 10, 64); fid > 0 {
				if rows := s.catQueryMaps("select host_path from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(row, "id")); len(rows) > 0 {
					host = mapStr(rows[0], "host_path")
				}
			}
		}
		if host == "" {
			if rows := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", mapInt64Must(row, "id")); len(rows) > 0 {
				host = mapStr(rows[0], "host_path")
			}
		}
		ver = filepath.Base(host)
	} else {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if pub == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	stopped := strings.HasSuffix(strings.ToLower(ep), "/stopped")
	// Track active client sessions so GET /emby/Sessions (Emby Web / cast /
	// dashboards) reflects what is playing. Sessions are keyed by device.
	s.embyTrackSession(r, itemID, pub, ms, ticks, stopped, m)
	s.catalogProgressSave(pub, ver, ticks, 0, stopped, s.reqUserKey(r))
	w.WriteHeader(http.StatusNoContent)
}

type embyClientSession struct {
	ID, UserID, UserName                        string
	DeviceID, DeviceName, Client, ClientVersion string
	ItemID, ItemName, ItemType, SeriesName      string
	IndexNumber, ParentIndexNumber              int
	PositionTicks                               int64
	IsPaused                                    bool
	PlaySessionID                               string
	UpdatedAt                                   time.Time
}

func (s *Server) embyTrackSession(r *http.Request, itemID, pub, ms string, ticks int64, stopped bool, body map[string]any) {
	// Emby Web passes client/device metadata as query params on POST
	// /Sessions/Playing* (not headers), so check both.
	hq := func(names ...string) string {
		for _, n := range names {
			if v := strings.TrimSpace(r.Header.Get(n)); v != "" {
				return v
			}
			if v := strings.TrimSpace(r.URL.Query().Get(n)); v != "" {
				return v
			}
		}
		return ""
	}
	devID := hq("X-Emby-Device-Id", "X-Emby-DeviceId")
	key := devID
	if key == "" {
		key = "default"
	}
	u := currentAuthUser(r)
	uid, uname := "default", ""
	if u != nil {
		uid, uname = u.ID, u.Username
	}
	s.embySess.WithLock(func(sessMap map[string]*embyClientSession) {
		if stopped {
			delete(sessMap, key)
			return
		}
		sess := sessMap[key]
		if sess == nil {
			sess = &embyClientSession{ID: "mma-" + key, DeviceID: devID}
			sessMap[key] = sess
		}
		sess.UserID, sess.UserName = uid, uname
		sess.DeviceName = catFirst(hq("X-Emby-Device-Name", "X-Emby-Device"), sess.DeviceName)
		sess.Client = catFirst(hq("X-Emby-Client"), sess.Client, "Emby")
		sess.ClientVersion = catFirst(hq("X-Emby-Client-Version"), sess.ClientVersion)
		if v, ok := body["PlaySessionId"].(string); ok && v != "" {
			sess.PlaySessionID = v
		}
		if v, ok := body["IsPaused"].(bool); ok {
			sess.IsPaused = v
		}
		sess.PositionTicks = ticks
		sess.UpdatedAt = time.Now()
		if itemID == itemIDPrev(sess) && sess.ItemName != "" {
			return
		}
		// Resolve item metadata for NowPlayingItem.
		if strings.HasPrefix(itemID, "ep_") {
			if _, fid, ok := embyParseEpisodeID(itemID); ok {
				if row := s.embyRowByPublic(pub); row != nil {
					sess.ItemID = itemID
					sess.ItemType = "Episode"
					sess.SeriesName = embySeriesNameOf(row)
					sess.ItemName = sess.SeriesName
					files := s.catQueryMaps("select * from media_file where id=? limit 1", fid)
					if len(files) > 0 {
						if name := catalogFileLabel(files[0], true); name != "" && name != "默认" {
							sess.ItemName = name
						}
						sess.IndexNumber = int(mapInt64Must(files[0], "episode_no"))
						sess.ParentIndexNumber = int(embyFileSeason(row, files[0]))
					}
				}
			}
		} else if strings.HasPrefix(itemID, "mv_") {
			if row := s.embyRowByPublic(pub); row != nil {
				sess.ItemID = itemID
				sess.ItemType = "Movie"
				sess.ItemName = mapStr(row, "title")
				sess.SeriesName = ""
				sess.IndexNumber, sess.ParentIndexNumber = 0, 0
			}
		}
	})
}

func itemIDPrev(sess *embyClientSession) string {
	if sess == nil {
		return ""
	}
	return sess.ItemID
}

func (s *Server) embySessionsList(w http.ResponseWriter, r *http.Request) {
	active := 300
	if v := parseLimit(r.URL.Query().Get("ActiveWithinSeconds"), 0); v > 0 {
		active = v
	}
	u := currentAuthUser(r)
	isAdmin := u == nil || u.IsOwner || u.IsAdmin
	now := time.Now()
	out := []map[string]any{}
	s.embySess.WithLock(func(sessMap map[string]*embyClientSession) {
		for k, sess := range sessMap {
			if now.Sub(sess.UpdatedAt) > time.Duration(active)*time.Second {
				delete(sessMap, k)
				continue
			}
			if !isAdmin && u != nil && sess.UserID != u.ID {
				continue
			}
			np := map[string]any{
				"Id": sess.ItemID, "Name": sess.ItemName, "Type": sess.ItemType,
				"MediaType": "Video", "ServerId": s.embyCompatServerID(),
				"SeriesName": sess.SeriesName, "IndexNumber": sess.IndexNumber, "ParentIndexNumber": sess.ParentIndexNumber,
			}
			out = append(out, map[string]any{
				"Id": sess.ID, "UserId": sess.UserID, "UserName": sess.UserName,
				"DeviceId": sess.DeviceID, "DeviceName": sess.DeviceName, "Client": sess.Client,
				"ApplicationVersion": sess.ClientVersion, "LastActivityDate": embyDate(sess.UpdatedAt.Unix()),
				"PlayableMediaTypes": []string{"Video"}, "SupportedCommands": []string{"Play", "Pause", "Stop", "Seek"},
				"NowPlayingItem": np,
				"PlayState": map[string]any{
					"PositionTicks": sess.PositionTicks, "IsPaused": sess.IsPaused,
					"PlayMethod": "DirectPlay", "CanSeek": true, "PlaySessionId": sess.PlaySessionID,
				},
			})
		}
	})
	writeJSON(w, 200, out)
}

func (s *Server) embyLatest(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	libName := ""
	if pid := strings.TrimSpace(r.URL.Query().Get("ParentId")); strings.HasPrefix(pid, "lib_") {
		libName = s.embyLibNameByPublicID(strings.TrimPrefix(pid, "lib_"))
	}
	// Ordered by date desc, so fetching a small multiple of Limit is enough to
	// cover duplicate series rows while avoiding a full-catalog scan per call.
	rows := s.embyQueryRowsN(r, libName, "", "", "i.date_created desc, i.id desc", limit*4+40)
	items := []map[string]any{}
	seen := map[string]bool{}
	for _, row := range rows {
		var dto map[string]any
		if mapInt64Must(row, "ec") > 0 {
			lib := mapStr(row, "lib")
			key := embySeriesKeyOf(row)
			sid := embySeriesID(lib, key)
			if seen[sid] {
				continue
			}
			seen[sid] = true
			rows := s.embySeriesRows(r, lib, key)
			if len(rows) == 0 {
				rows = []map[string]any{row}
			}
			dto = s.embySeriesDTO(embySeriesGroup{rows: rows}, r)
		} else {
			dto = s.embyMovieDTO(row, r)
		}
		items = append(items, dto)
		if len(items) >= limit {
			break
		}
	}
	writeJSON(w, 200, items)
}

func (s *Server) embyResume(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	c := s.catUsable()
	items := []map[string]any{}
	seenID := map[string]bool{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	prog := s.userQueryMaps(`select item_id, media_file_id, position_ms from play_progress
		where user_key=? and position_ms>0 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(prog))
	for _, pr := range prog {
		ids = append(ids, mapInt64Must(pr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	for _, pr := range prog {
		if len(items) >= limit {
			break
		}
		it := rowsByID[mapInt64Must(pr, "item_id")]
		if it == nil || !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		fid := mapInt64Must(pr, "media_file_id")
		files := s.catQueryMaps("select * from media_file where id=? limit 1", fid)
		if len(files) == 0 {
			continue
		}
		var dto map[string]any
		if mapInt64Must(files[0], "episode_no") > 0 {
			all := s.embyEpisodeFilesFor(r, row, files[0])
			if len(all) > 0 {
				dto = s.embyEpisodeDTOWithFiles(all[0].item, all[0].file, all, r)
			} else {
				dto = s.embyEpisodeDTO(row, files[0], r)
			}
		} else {
			dto = s.embyMovieDTO(row, r)
		}
		dto["UserData"] = map[string]any{"PlaybackPositionTicks": mapInt64Must(pr, "position_ms") * 10000, "Played": false}
		if id, _ := dto["Id"].(string); id != "" {
			if seenID[id] {
				continue
			}
			seenID[id] = true
		}
		items = append(items, dto)
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

func (s *Server) embyNextUp(w http.ResponseWriter, r *http.Request) {
	if !s.embyRequireAuth(w, r) {
		return
	}
	limit := parseLimit(r.URL.Query().Get("Limit"), 20)
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	c := s.catUsable()
	items := []map[string]any{}
	if c == nil {
		writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": 0, "StartIndex": 0, "HasMore": false})
		return
	}
	userKey := s.reqUserKey(r)
	allowed := s.allowedLibraries(r)
	prog := s.userQueryMaps(`select item_id, media_file_id, position_ms from play_progress
		where user_key=? and position_ms>0 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(prog))
	for _, pr := range prog {
		ids = append(ids, mapInt64Must(pr, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	seenSeries := map[string]bool{}
	matched := 0
	for _, pr := range prog {
		if len(items) >= limit || matched >= 100 {
			break
		}
		it := rowsByID[mapInt64Must(pr, "item_id")]
		if it == nil || !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		matched++
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		files := s.catQueryMaps("select * from media_file where id=? and item_id=? limit 1", mapInt64Must(pr, "media_file_id"), mapInt64Must(row, "id"))
		if len(files) == 0 || mapInt64Must(files[0], "episode_no") <= 0 {
			continue
		}
		lib := mapStr(row, "lib")
		key := embySeriesKeyOf(row)
		sk := lib + "\x00" + key
		if seenSeries[sk] {
			continue
		}
		seenSeries[sk] = true
		seriesRows := s.embySeriesRows(r, lib, key)
		eps := s.embyEpisodesForRows(r, seriesRows)
		season := embyFileSeason(row, files[0])
		epNo := int(mapInt64Must(files[0], "episode_no"))
		cur := -1
		for i, ep := range eps {
			sn, _ := ep["ParentIndexNumber"].(int)
			en, _ := ep["IndexNumber"].(int)
			if sn == season && en == epNo {
				cur = i
				break
			}
		}
		if cur < 0 {
			continue
		}
		for i := cur + 1; i < len(eps); i++ {
			ud, _ := eps[i]["UserData"].(map[string]any)
			if played, _ := ud["Played"].(bool); played {
				continue
			}
			items = append(items, eps[i])
			break
		}
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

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
		if it == nil || !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		row := s.embyRowByPublic(mapStr(it, "public_id"))
		if row == nil {
			continue
		}
		if mapInt64Must(row, "ec") > 0 {
			items = append(items, s.embySeriesDTO(embySeriesGroup{rows: []map[string]any{row}}, r))
		} else {
			items = append(items, s.embyMovieDTO(row, r))
		}
	}
	writeJSON(w, 200, map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false})
}

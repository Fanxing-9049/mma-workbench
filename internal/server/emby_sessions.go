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

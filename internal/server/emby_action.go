package server

import (
	"encoding/json"
	"fmt"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// embyActionPermission classifies viewer-safe actions (favorites/watched) as
// library.view and admin metadata actions as metadata.edit. Unknown actions
// default to the stricter permission (fail closed).
func embyActionPermission(act string) string {
	switch act {
	case "favorite", "unfavorite", "played", "unplayed":
		return permLibraryView
	default:
		return permMetadataEdit
	}
}

func (s *Server) embyAction(act, iid string) (int, map[string]any) {
	switch act {
	case "refresh":
		code, _, err := s.embyAPI("POST", "/Items/"+iid+"/Refresh",
			url.Values{
				"MetadataRefreshMode": {"FullRefresh"},
				"ImageRefreshMode":    {"FullRefresh"},
				"ReplaceAllMetadata":  {"false"},
				"ReplaceAllImages":    {"false"},
				"Recursive":           {"false"},
			}, nil, 60*time.Second)
		if err != nil {
			if se, ok := err.(*statusError); ok {
				return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
			}
			return 500, map[string]any{"error": err.Error()}
		}
		return 200, map[string]any{"ok": true, "code": code}

	case "nfo_push":
		db, err := s.embyDB()
		if err != nil {
			return 500, map[string]any{"error": err.Error()}
		}
		rows, err := queryMaps(db, "select Path from MediaItems where Id = ?", iid)
		if err != nil || len(rows) == 0 || mapStr(rows[0], "Path") == "" {
			return 404, map[string]any{"error": "item not found"}
		}
		rawPath := mapStr(rows[0], "Path")
		folder := pyDirname(s.embyHost(rawPath))
		stem := strings.TrimSuffix(pyBasename(rawPath), filepath.Ext(pyBasename(rawPath)))
		nfo := nfopkg.ParseNfoFolder(folder, stem)
		if nfo == nil {
			return 400, map[string]any{"error": "目录里没有 NFO 文件"}
		}
		plot := orEmpty(nfo["plot"])
		genres, _ := nfo["genres"].([]string)
		premiered := orEmpty(nfo["premiered"])
		yearVal := nfo["year"]
		changed := []string{}
		if plot != "" || len(genres) > 0 || premiered != "" || pyTruthy(yearVal) {
			_, users, err := s.embyJSON("GET", "/Users", nil, nil, 60*time.Second)
			if err != nil {
				if se, ok := err.(*statusError); ok {
					return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
				}
				return 500, map[string]any{"error": err.Error()}
			}
			uid := ""
			if arr, ok := users.([]any); ok && len(arr) > 0 {
				if m, ok := arr[0].(map[string]any); ok {
					uid = orEmpty(m["Id"])
				}
			}
			if uid == "" {
				return 502, map[string]any{"error": "拿不到 Emby 用户"}
			}
			_, dtoAny, err := s.embyJSON("GET", "/Users/"+uid+"/Items/"+iid, nil, nil, 60*time.Second)
			if err != nil {
				if se, ok := err.(*statusError); ok {
					return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
				}
				return 500, map[string]any{"error": err.Error()}
			}
			dto, ok := dtoAny.(map[string]any)
			if !ok {
				return 500, map[string]any{"error": "Emby 返回格式异常"}
			}
			if plot != "" {
				dto["Overview"] = plot
				changed = append(changed, "Overview")
			}
			if len(genres) > 0 {
				dto["Genres"] = genres
				gi := make([]map[string]any, 0, len(genres))
				for _, g := range genres {
					gi = append(gi, map[string]any{"Name": g})
				}
				dto["GenreItems"] = gi
				changed = append(changed, "Genres")
			}
			if premiered != "" {
				dto["PremiereDate"] = premiered + "T00:00:00.0000000Z"
				changed = append(changed, "PremiereDate")
			}
			if pyTruthy(yearVal) {
				dto["ProductionYear"] = numInt(yearVal)
				changed = append(changed, "ProductionYear")
			}
			if _, _, err := s.embyAPI("POST", "/Items/"+iid, nil, dto, 60*time.Second); err != nil {
				if se, ok := err.(*statusError); ok {
					return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
				}
				return 500, map[string]any{"error": err.Error()}
			}
		}
		return 200, map[string]any{"ok": true, "changed": changed, "nfo": nfo["file"], "empty_plot": plot == ""}

	case "mdc_add":
		it := s.catItemByPublic(iid)
		if it == nil {
			return 404, map[string]any{"error": "item not found"}
		}
		if s.westernLibrary(mapStr(it, "lib")) {
			return 409, map[string]any{"error": "欧美库由 western-watch 管理，不走 MDC"}
		}
		if !s.mdcEnabled() {
			return 400, map[string]any{"error": "MDCNG 未启用"}
		}
		elig, info, linked := s.mdcItemState(it)
		if !elig {
			return 400, map[string]any{"error": "非 MDC 库"}
		}
		if linked {
			return 409, map[string]any{"error": fmt.Sprintf("已关联 MDC 任务 #%d，请使用重刮", info.ID), "mdc_id": info.ID}
		}
		itemID := mapInt64Must(it, "id")
		files := s.catQueryMaps(`select host_path from media_file where item_id=? order by is_primary desc, id`, itemID)
		paths := []string{}
		seen := map[string]bool{}
		for _, f := range files {
			mp := s.containerPath(mapStr(f, "host_path"))
			if mp == "" || seen[mp] {
				continue
			}
			seen[mp] = true
			paths = append(paths, mp)
		}
		if len(paths) == 0 {
			return 400, map[string]any{"error": "没有可提交的媒体文件"}
		}
		payload := map[string]any{
			"pathes": paths, "target_folder": "", "link_mode": 3,
			"delete_empty_parent_after_move": false, "job_mode": "scrape",
			"metadata_dir_mode": "in_place",
			"skip_options": map[string]any{
				"skip_existing_nfo": false, "verify_local_metadata_before_skip": false,
			},
		}
		code, text := s.mdcRequest("/api/manual-jobs", payload, "POST")
		if code < 200 || code >= 300 {
			return 502, map[string]any{"error": "MDCNG 创建任务失败", "code": code, "body": truncateRunes(text, 300)}
		}
		jobID := int64(0)
		var resp map[string]any
		if json.Unmarshal([]byte(text), &resp) == nil {
			for _, k := range []string{"job_id", "id"} {
				if v := numInt64(resp[k]); v > 0 {
					jobID = v
					break
				}
			}
		}
		if jobID == 0 {
			if c2, t2 := s.mdcRequest("/api/manual-jobs?limit=1", nil, "GET"); c2 >= 200 && c2 < 300 {
				var lr struct {
					Data []map[string]any `json:"data"`
				}
				if json.Unmarshal([]byte(t2), &lr) == nil {
					for _, row := range lr.Data {
						if v := numInt64(row["id"]); v > jobID {
							jobID = v
						}
					}
				}
			}
		}
		s.invalidateMdcDirs()
		s.refreshMdcItemIndex()
		s.gapCacheClear()
		return 200, map[string]any{"ok": true, "job_id": jobID, "paths": paths}

	case "mdc_restart":
		var catIt map[string]any
		if v := s.catItemByPublic(iid); v != nil {
			catIt = v
			if s.westernLibrary(mapStr(v, "lib")) {
				return 409, map[string]any{"error": "欧美库由 western-watch 管理，不走 MDC"}
			}
		}
		if !s.mdcEnabled() {
			return 400, map[string]any{"error": "MDCNG 未启用"}
		}
		var tid int64
		folder := ""
		if db, err := s.embyDB(); err == nil {
			if rows, err := queryMaps(db, "select Path from MediaItems where Id = ?", iid); err == nil && len(rows) > 0 && mapStr(rows[0], "Path") != "" {
				folder = pyDirname(s.embyHost(mapStr(rows[0], "Path")))
			}
		}
		if folder != "" {
			if m := s.mdcDirMap()[filepath.Clean(folder)]; m != nil {
				tid = numInt64(m[0])
			}
		}
		if tid == 0 {
			it := catIt
			if it == nil {
				it = s.catItemByPublic(iid)
			}
			if it == nil {
				return 404, map[string]any{"error": "item not found"}
			}
			_, info, linked := s.mdcItemState(it)
			if !linked {
				return 404, map[string]any{"error": "没有匹配到 MDC 任务"}
			}
			tid = info.ID
		}
		if mdb, err := s.mdcDB(); err == nil {
			if r2, err := queryMaps(mdb, "select source_path from task where id = ?", tid); err == nil && len(r2) > 0 {
				src := s.hostPath(mapStr(r2[0], "source_path"))
				if src == "" || !pathExists(src) {
					return 409, map[string]any{"error": "源文件已不在 MDCNG 监控目录，MDC 重刮会失败；请改用 Emby 刷新或 NFO 回写"}
				}
			}
		}
		code, text := s.mdcRequest(fmt.Sprintf("/api/tasks/%d/restart", tid), map[string]any{}, "POST")
		s.invalidateStats()
		status := 200
		if code >= 400 {
			status = code
		}
		return status, map[string]any{"ok": code < 400, "mdc_id": tid, "code": code, "body": truncateRunes(text, 300)}
	}
	return 400, map[string]any{"error": "unknown action"}
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ---- Emby progress reporting ----

func (s *Server) embyProgress(req map[string]any) map[string]any {
	iid := orEmpty(req["id"])
	ticks := numInt64(req["ticks"])
	ver := orEmpty(req["ver"])
	stopped := pyTruthy(req["stopped"])
	saveTicks := ticks
	if stopped {
		saveTicks = 0
	}
	s.prog.set(iid, ver, saveTicks)
	if !s.embyUp() {
		return map[string]any{"ok": true, "local": true, "emby": false}
	}
	body := map[string]any{
		"ItemId": iid, "MediaSourceId": orEmpty(req["msid"]), "PlaySessionId": orEmpty(req["session"]),
		"PositionTicks": ticks, "CanSeek": true, "IsPaused": pyTruthy(req["paused"]), "IsMuted": false,
	}
	path := "/Sessions/Playing/Progress"
	if stopped {
		body["EventName"] = "Stop"
		path = "/Sessions/Playing/Stopped"
	} else {
		body["EventName"] = "TimeUpdate"
	}
	tok := s.embyUserToken()
	data := store.JSONBytes(body)
	status, _, _, err := s.fetch("POST", strings.TrimRight(s.cfgSnap().EmbyURL, "/")+path, data,
		map[string]string{"X-Emby-Token": tok, "Content-Type": "application/json"}, 6*time.Second, s.apiClient)
	if err != nil {
		return map[string]any{"ok": true, "local": true, "error": err.Error()}
	}
	return map[string]any{"ok": true, "local": true, "code": status}
}

// ---- home rails ----

// homeLibLatest mirrors home_lib_latest(libname, limit).

package server

import (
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

	case "mdc_restart":
		if !s.mdcEnabled() {
			return 400, map[string]any{"error": "MDCNG 未启用"}
		}
		db, err := s.embyDB()
		if err != nil {
			return 500, map[string]any{"error": err.Error()}
		}
		rows, err := queryMaps(db, "select Path from MediaItems where Id = ?", iid)
		if err != nil || len(rows) == 0 || mapStr(rows[0], "Path") == "" {
			return 404, map[string]any{"error": "item not found"}
		}
		folder := pyDirname(s.embyHost(mapStr(rows[0], "Path")))
		m := s.mdcDirMap()[filepath.Clean(folder)]
		if m == nil {
			return 404, map[string]any{"error": "没有匹配到 MDC 任务"}
		}
		tid := numInt64(m[0])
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
	status, _, _, err := s.fetch("POST", strings.TrimRight(s.cfg.EmbyURL, "/")+path, data,
		map[string]string{"X-Emby-Token": tok, "Content-Type": "application/json"}, 6*time.Second, s.apiClient)
	if err != nil {
		return map[string]any{"ok": true, "local": true, "error": err.Error()}
	}
	return map[string]any{"ok": true, "local": true, "code": status}
}

// ---- home rails ----

// homeLibLatest mirrors home_lib_latest(libname, limit).

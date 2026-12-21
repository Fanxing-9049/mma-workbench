package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func (s *Server) embyLibCounts(lib Library) (map[string]any, error) {
	pat := strings.TrimRight(lib.Path, "/") + "/%"
	db, err := s.embyDB()
	if err != nil {
		return nil, err
	}
	var total, noPoster, noOverview sql.NullInt64
	err = db.QueryRow("select count(*), "+
		"sum(case when Images is null or Images='' or Images not like '%Primary%' then 1 else 0 end), "+
		"sum(case when Overview is null or Overview='' then 1 else 0 end) "+
		"from MediaItems where type=5 and Path like ?", pat).Scan(&total, &noPoster, &noOverview)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": lib.Name, "total": total.Int64, "no_poster": noPoster.Int64, "no_overview": noOverview.Int64}, nil
}

func (s *Server) embyOverview(force bool) map[string]any {
	if c := s.ensureCatalog(); c.usableNow() {
		return c.overview()
	}
	s.embyOVMu.Lock()
	if !force && s.embyOVSet && time.Since(s.embyOVAt) < 120*time.Second {
		v := s.embyOVV.data
		s.embyOVMu.Unlock()
		return v
	}
	s.embyOVMu.Unlock()
	elibs := []Library{}
	if s.embyDBOk() {
		elibs = s.embyPageLibraries()
	}
	libs := []map[string]any{}
	var total, np, no int64
	if len(elibs) > 0 {
		res := make([]map[string]any, len(elibs))
		errs := make([]error, len(elibs))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for i, l := range elibs {
			wg.Add(1)
			go func(i int, l Library) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				res[i], errs[i] = s.embyLibCounts(l)
			}(i, l)
		}
		wg.Wait()
		failed := false
		for _, e := range errs {
			if e != nil {
				failed = true
				break
			}
		}
		if failed {
			res = nil
			for _, l := range elibs {
				if x, err := s.embyLibCounts(l); err == nil {
					res = append(res, x)
				}
			}
		}
		for _, x := range res {
			if x == nil {
				continue
			}
			if numInt64(x["total"]) <= 0 {
				continue
			}
			libs = append(libs, x)
			total += numInt64(x["total"])
			np += numInt64(x["no_poster"])
			no += numInt64(x["no_overview"])
		}
	}
	out := map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libs, "ts": unixFloat(time.Now())}
	s.embyOVMu.Lock()
	s.embyOVV = &embyOverviewCache{data: out}
	s.embyOVAt = time.Now()
	s.embyOVSet = true
	s.embyOVMu.Unlock()
	return out
}

// embyItems mirrors _emby_items(q): paged listing of Emby library items with 120s cache.

func (s *Server) embyItems(q url.Values, allowed map[string]bool) (int, any) {
	lib := strings.TrimSpace(q.Get("lib"))
	f := q.Get("filter")
	if f == "" {
		f = "any"
	}
	if _, ok := embyFilters[f]; !ok {
		f = "any"
	}
	term := strings.TrimSpace(q.Get("q"))
	page := parseClampedInt(q.Get("page"), 1, 1, 100000)
	size := parseClampedInt(q.Get("size"), 24, 1, 60)
	if c := s.ensureCatalog(); c.usableNow() {
		return 200, c.items(lib, f, term, page, size, allowed)
	}
	ck := fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", lib, f, term, page, size)
	if payload, ok := s.itemsC.Get(ck); ok {
		return 200, rawJSON(payload)
	}
	if !s.embyDBOk() {
		return 200, map[string]any{"total": 0, "page": page, "size": size, "items": []any{}, "sid": "",
			"error": "未配置 Emby 数据库（library.db）"}
	}
	elibs := s.embyPageLibraries()
	lw, lwa := s.embyLibsWhere(elibs)
	where := []string{"type=5", lw, embyFilters[f]}
	args := append([]any{}, lwa...)
	if lib != "" {
		var hitLib *Library
		for i := range elibs {
			if elibs[i].Name == lib {
				hitLib = &elibs[i]
				break
			}
		}
		if hitLib == nil {
			return 400, map[string]any{"error": "bad lib"}
		}
		where = append(where, "Path like ?")
		args = append(args, strings.TrimRight(hitLib.Path, "/")+"/%")
	}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(Name like ? or Path like ?)")
		args = append(args, like, like)
	}
	w := strings.Join(where, " and ")
	db, err := s.embyDB()
	if err != nil {
		return 500, map[string]any{"error": err.Error()}
	}
	var total int64
	db.QueryRow("select count(*) from MediaItems where "+w, args...).Scan(&total)
	rows, err := queryMaps(db, "select Id, Name, Path, Images, Overview, ProductionYear, PremiereDate from MediaItems where "+w+
		" order by Name limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		return 500, map[string]any{"error": err.Error()}
	}
	mp := map[string][]any{}
	if s.mdcEnabled() {
		mp = s.mdcDirMap()
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		path := mapStr(r, "Path")
		folder := pyDirname(s.embyHost(path))
		hasNfo, hasPosterFile := false, false
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				low := strings.ToLower(e.Name())
				if strings.HasSuffix(low, ".nfo") {
					hasNfo = true
				}
				if strings.Contains(low, "poster") {
					hasPosterFile = true
				}
			}
		}
		var mdcID any
		mdcNumber := ""
		if m := mp[filepath.Clean(folder)]; m != nil {
			mdcID = m[0]
			mdcNumber = pyStr(m[1])
		}
		img := mapStr(r, "Images")
		overview := mapStr(r, "Overview")
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": mapStr(r, "Name"), "path": path, "folder": folder,
			"lib":          s.libOfPath(path, elibs),
			"has_poster":   strings.Contains(img, "Primary"),
			"has_overview": strings.TrimSpace(overview) != "",
			"has_nfo":      hasNfo, "has_poster_file": hasPosterFile,
			"mdc_id": mdcID, "mdc_number": mdcNumber,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
	}
	payload := jsonBytes(map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": s.embyServerID()})
	s.itemsC.Put(ck, payload)
	return 200, rawJSON(payload)
}

// ---- mdc_dir_map / mdc task ----

func (s *Server) mdcDirMap() map[string][]any {
	s.mdcDirsMu.Lock()
	defer s.mdcDirsMu.Unlock()
	if s.mdcDirsSet && time.Since(s.mdcDirsAt) < 120*time.Second {
		return s.mdcDirsV
	}
	mp := map[string][]any{}
	const P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	if db, err := s.mdcDB(); err == nil {
		if rows, err := queryMaps(db, "select id, target_path, number from task where status=2 and target_path like ?", P+"%"); err == nil {
			for _, r := range rows {
				d := strings.Replace(slashDir(mapStr(r, "target_path")), P, s.cfg.EmbyMediaHost+"R+18/JAV/", 1)
				id, _ := mapInt64(r, "id")
				mp[filepath.Clean(d)] = []any{id, mapStr(r, "number")}
			}
		}
	}
	s.mdcDirsV, s.mdcDirsAt, s.mdcDirsSet = mp, time.Now(), true
	return mp
}

func (s *Server) invalidateMdcDirs() {
	s.mdcDirsMu.Lock()
	s.mdcDirsAt = time.Time{}
	s.mdcDirsMu.Unlock()
}

func (s *Server) mdcTask(tid string) (any, error) {
	status, _, b, err := s.fetch("GET", strings.TrimRight(s.cfg.MdcAPI, "/")+"/api/tasks/"+tid, nil, nil, 15*time.Second, s.apiClient)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, &statusError{Code: status, Body: b}
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// ---- Emby posters/images ----

// embyPosterBytes returns poster bytes and, when served from a local file, its path
// (local files are streamed with Cache-Control max-age=3600 like the Python _file()).

func (s *Server) embyPosterBytes(iid string) ([]byte, string) {
	if row := s.itemRow(iid); row != nil {
		if hp := s.imagesLocal(row)["Primary"]; hp != "" && fileExists(hp) {
			if b, err := os.ReadFile(hp); err == nil {
				return b, hp
			}
		}
		folder := pyDirname(s.mediaHostFile(mapStr(row, "Path")))
		if folder != "" && dirExists(folder) {
			if ents, err := os.ReadDir(folder); err == nil {
				names := make([]string, 0, len(ents))
				for _, e := range ents {
					names = append(names, e.Name())
				}
				if p := findPoster(folder, names); p != "" && fileExists(p) {
					if b, err := os.ReadFile(p); err == nil {
						return b, p
					}
				}
			}
		}
	}
	if _, b, err := s.embyAPI("GET", "/Items/"+iid+"/Images/Primary",
		url.Values{"maxHeight": {"420"}, "quality": {"90"}}, nil, 10*time.Second); err == nil && len(b) > 0 {
		return b, ""
	}
	return nil, ""
}

// embyImageBytes returns backdrop/poster bytes (and the local path when local), falling back to the Emby API.

func (s *Server) embyImageBytes(iid, kind string) ([]byte, string) {
	if row := s.itemRow(iid); row != nil {
		imgs := s.imagesLocal(row)
		hp := imgs["Backdrop"]
		keys := []string{"fanart", "backdrop", "thumb"}
		if kind == "poster" {
			hp = imgs["Primary"]
			keys = []string{"poster", "folder", "cover"}
		}
		if hp == "" {
			folder := pyDirname(s.mediaHostFile(mapStr(row, "Path")))
			hp = findArt(folder, keys)
		}
		if hp != "" && fileExists(hp) {
			if b, err := os.ReadFile(hp); err == nil {
				return b, hp
			}
		}
	}
	kindName := "Backdrop"
	if kind == "poster" {
		kindName = "Primary"
	}
	if _, b, err := s.embyAPI("GET", "/Items/"+iid+"/Images/"+kindName,
		url.Values{"maxHeight": {"720"}, "quality": {"85"}}, nil, 10*time.Second); err == nil && len(b) > 0 {
		return b, ""
	}
	return nil, ""
}

// ---- Emby actions ----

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
		nfo := parseNfoFolder(folder, stem)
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
	data := jsonBytes(body)
	status, _, _, err := s.fetch("POST", strings.TrimRight(s.cfg.EmbyURL, "/")+path, data,
		map[string]string{"X-Emby-Token": tok, "Content-Type": "application/json"}, 6*time.Second, s.apiClient)
	if err != nil {
		return map[string]any{"ok": true, "local": true, "error": err.Error()}
	}
	return map[string]any{"ok": true, "local": true, "code": status}
}

// ---- home rails ----

// homeLibLatest mirrors home_lib_latest(libname, limit).

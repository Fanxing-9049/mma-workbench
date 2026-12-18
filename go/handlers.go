package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	statusGroup = map[string][]int{
		"all": nil, "waiting": {0, 3}, "processing": {1, 4}, "done": {2},
		"failed": {-1}, "aborted": {-2}, "skipped": {5},
	}
	statusText  = map[int]string{-2: "已终止", -1: "失败", 0: "等待中", 1: "处理中", 2: "已完成", 3: "整理等待", 4: "整理中", 5: "已跳过"}
	triggerText = map[int]string{0: "手动", 1: "监控"}
	linkText    = map[int]string{0: "硬链", 1: "复制", 2: "移动", 3: "原地", 4: "软链"}
	taskFilters = map[string]string{
		"all":       "1=1",
		"invalid":   "(coalesce(actors,'') = '' or coalesce(title,'') = '' or coalesce(number,'') = '')",
		"no_actors": "(actors is null or actors = '')",
		"no_title":  "(title is null or title = '')",
		"no_poster": "(image_result is null or image_result = '' or image_result = '{}')",
		"no_meta":   "(metadata is null or metadata = '' or metadata = '{}')",
		"error":     "(error_message is not null and error_message != '')",
	}
	missingKeys = []string{"invalid", "no_poster", "no_meta", "error"}
	statsCache  = struct {
		sync.Mutex
		at     time.Time
		v      map[string]any
		loaded bool
	}{}
	statsRefreshMu sync.Mutex
	mdcDirsCache   = struct {
		sync.Mutex
		at time.Time
		v  map[string][2]any
	}{}
	homeMdcCache = struct {
		sync.Mutex
		at time.Time
		v  map[string]any
	}{}
)

func diskUsage(p string) (total, used, free int64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(p, &st); err != nil {
		return 0, 0, 0, err
	}
	total = int64(st.Blocks) * int64(st.Bsize)
	free = int64(st.Bavail) * int64(st.Bsize)
	used = total - int64(st.Bfree)*int64(st.Bsize)
	return total, used, free, nil
}

func mdcScrapePrefix() string {
	v := strings.TrimSpace(os.Getenv("MMA_MDC_SCRAPE_PREFIX"))
	if v == "" {
		sysCfgMu.Lock()
		v = strings.TrimSpace(str(sysCfg["mdc_scrape_prefix"]))
		sysCfgMu.Unlock()
	}
	if v == "" {
		v = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	}
	if !strings.HasSuffix(v, "/") {
		v += "/"
	}
	return v
}

func mdcMediaPrefix() string {
	v := strings.TrimSpace(os.Getenv("MMA_MDC_MEDIA_PREFIX"))
	if v == "" {
		sysCfgMu.Lock()
		v = strings.TrimSpace(str(sysCfg["mdc_media_prefix"]))
		sysCfgMu.Unlock()
	}
	if v == "" {
		host := strings.TrimRight(EmbyMediaHost, "/")
		if host == "" {
			host = "/media/115"
		}
		v = host + "/R+18/JAV/"
	}
	if !strings.HasSuffix(v, "/") {
		v += "/"
	}
	return v
}

func mdcDirMap() map[string][2]any {
	mdcDirsCache.Lock()
	if mdcDirsCache.v != nil && time.Since(mdcDirsCache.at) < 2*time.Minute {
		v := mdcDirsCache.v
		mdcDirsCache.Unlock()
		return v
	}
	mdcDirsCache.Unlock()
	mp := map[string][2]any{}
	P := mdcScrapePrefix()
	target := mdcMediaPrefix()
	rows, err := queryMaps(DBFile, "select id, target_path, number from task where status=2 and target_path like ?", P+"%")
	if err == nil {
		for _, r := range rows {
			d := filepath.Dir(str(r["target_path"]))
			d = strings.Replace(d, P, target, 1)
			mp[d] = [2]any{intval(r["id"]), str(r["number"])}
		}
	}
	mdcDirsCache.Lock()
	mdcDirsCache.v = mp
	mdcDirsCache.at = time.Now()
	mdcDirsCache.Unlock()
	return mp
}

func computeStats() map[string]any {
	if !features.Mdc {
		return map[string]any{"total": 0, "status": map[string]any{}, "missing": map[string]any{}, "today": map[string]any{}}
	}
	byStatus := map[int]int64{}
	rows, err := queryMaps(DBFile, "select status, count(*) as n from task group by status")
	if err == nil {
		for _, r := range rows {
			byStatus[int(intval(r["status"]))] = intval(r["n"])
		}
	}
	groups := map[string]any{}
	for k, arr := range statusGroup {
		if arr == nil {
			continue
		}
		var s int64
		for _, x := range arr {
			s += byStatus[x]
		}
		groups[k] = s
	}
	filters := map[string]string{
		"invalid":   "(coalesce(actors,'') = '' or coalesce(title,'') = '' or coalesce(number,'') = '')",
		"no_poster": "(image_result is null or image_result = '' or image_result = '{}')",
		"no_meta":   "(metadata is null or metadata = '' or metadata = '{}')",
		"error":     "(error_message is not null and error_message != '')",
	}
	today := time.Now().Format("2006-01-02")
	cols := []string{"count(*) as n"}
	for _, k := range missingKeys {
		cols = append(cols, fmt.Sprintf("sum(case when %s then 1 else 0 end) as m_%s", filters[k], k))
	}
	cols = append(cols,
		"sum(case when substr(coalesce(started_at, created_at),1,10) = ? then 1 else 0 end) as t_total",
		"sum(case when substr(coalesce(started_at, created_at),1,10) = ? and status = 2 then 1 else 0 end) as t_done",
		"sum(case when substr(coalesce(started_at, created_at),1,10) = ? and status = -1 then 1 else 0 end) as t_fail")
	missing := map[string]any{}
	total := int64(0)
	totalT, doneT, failT := int64(0), int64(0), int64(0)
	if r, err := queryOne(DBFile, "select "+strings.Join(cols, ", ")+" from task", today, today, today); err == nil && r != nil {
		total = intval(r["n"])
		for _, k := range missingKeys {
			missing[k] = intval(r["m_"+k])
		}
		totalT, doneT, failT = intval(r["t_total"]), intval(r["t_done"]), intval(r["t_fail"])
	}
	return map[string]any{"total": total, "status": groups, "missing": missing,
		"today": map[string]any{"total": totalT, "done": doneT, "failed": failT}}
}

const statsTTL = 5 * time.Minute

func statsCachePath() string {
	if DataDir == "" {
		return ""
	}
	return filepath.Join(DataDir, "mma_stats_cache.json")
}

func statsCacheLoad() {
	statsCache.Lock()
	if statsCache.loaded || statsCache.v != nil {
		statsCache.loaded = true
		statsCache.Unlock()
		return
	}
	statsCache.loaded = true
	statsCache.Unlock()
	p := statsCachePath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var cf struct {
		At    int64          `json:"at"`
		Stats map[string]any `json:"stats"`
	}
	if json.Unmarshal(b, &cf) != nil || cf.Stats == nil {
		return
	}
	statsCache.Lock()
	if statsCache.v == nil {
		statsCache.v = cf.Stats
		statsCache.at = time.Unix(cf.At, 0)
	}
	statsCache.Unlock()
}

func statsCacheSave(v map[string]any) {
	p := statsCachePath()
	if p == "" {
		return
	}
	b, err := json.Marshal(map[string]any{"at": time.Now().Unix(), "stats": v})
	if err != nil {
		return
	}
	_ = writeAtomic(p, b)
}

func statsRefresh(force bool) map[string]any {
	statsRefreshMu.Lock()
	defer statsRefreshMu.Unlock()
	statsCacheLoad()
	statsCache.Lock()
	v, at := statsCache.v, statsCache.at
	statsCache.Unlock()
	if !force && v != nil && time.Since(at) < statsTTL {
		return v
	}
	nv := computeStats()
	statsCache.Lock()
	statsCache.v = nv
	statsCache.at = time.Now()
	statsCache.loaded = true
	statsCache.Unlock()
	statsCacheSave(nv)
	return nv
}

func getStats() map[string]any {
	statsCacheLoad()
	statsCache.Lock()
	v, at := statsCache.v, statsCache.at
	statsCache.Unlock()
	if v == nil {
		return statsRefresh(false)
	}
	if time.Since(at) > statsTTL {
		go statsRefresh(false)
	}
	return v
}

func handleStats(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	sendJSON(w, 200, getStats())
}

func taskWhere(r *http.Request) (string, []any, string, string, string) {
	st := queryParam(r, "status", "all")
	if _, ok := statusGroup[st]; !ok {
		st = "all"
	}
	f := queryParam(r, "filter", "all")
	if _, ok := taskFilters[f]; !ok {
		f = "all"
	}
	term := strings.TrimSpace(queryParam(r, "q", ""))
	where := []string{taskFilters[f]}
	args := []any{}
	if grp := statusGroup[st]; grp != nil {
		ph := []string{}
		for _, g := range grp {
			ph = append(ph, "?")
			args = append(args, g)
		}
		where = append(where, "status in ("+strings.Join(ph, ",")+")")
	}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(number like ? or title like ? or actors like ? or target_path like ? or source_path like ?)")
		for i := 0; i < 5; i++ {
			args = append(args, like)
		}
	}
	return strings.Join(where, " and "), args, st, f, term
}

// taskTotalCached 复用 /api/stats 的 5 分钟缓存总数，避免 /api/tasks、/api/ids
// 每次都对 1.1GB 的 task 表做 count(*) 全表扫描。
func taskTotalCached(st, f, term string) (int64, bool) {
	if term != "" {
		return 0, false
	}
	statsCacheLoad()
	statsCache.Lock()
	v := statsCache.v
	statsCache.Unlock()
	if v == nil {
		return 0, false
	}
	if st == "all" {
		if f == "all" {
			if n, ok := v["total"]; ok {
				return intval(n), true
			}
		}
		if m, ok := v["missing"].(map[string]any); ok {
			if n, ok := m[f]; ok {
				return intval(n), true
			}
		}
		return 0, false
	}
	if f == "all" {
		if sm, ok := v["status"].(map[string]any); ok {
			if n, ok := sm[st]; ok {
				return intval(n), true
			}
		}
	}
	return 0, false
}

func handleIDs(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	where, args, st, f, term := taskWhere(r)
	limit := intParam(r, "limit", 200, 1, 200)
	var total int64
	if n, ok := taskTotalCached(st, f, term); ok {
		total = n
	} else if cnt, _ := queryOne(DBFile, "select count(*) as n from task where "+where, args...); cnt != nil {
		total = intval(cnt["n"])
	}
	rows, _ := queryMaps(DBFile, "select id from task where "+where+" order by id desc limit ?", append(args, limit)...)
	ids := []any{}
	for _, x := range rows {
		ids = append(ids, x["id"])
	}
	sendJSON(w, 200, map[string]any{"total": total, "ids": ids})
}

func jsonObj(s string) map[string]any {
	var d map[string]any
	if err := json.Unmarshal([]byte(s), &d); err != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func catText(cat any) string {
	switch c := cat.(type) {
	case string:
		return c
	case map[string]any:
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := c[k]
			if m, ok := v.(map[string]any); ok {
				t := catText(m)
				if t != "" {
					return k + "/" + t
				}
				return k
			}
			if v != nil {
				return str(v)
			}
			return k
		}
	}
	return ""
}

func rowToItem(d map[string]any) map[string]any {
	ir := jsonObj(str(d["image_result"]))
	pr := jsonObj(str(d["parse_result"]))
	md := jsonObj(str(d["metadata"]))
	em, _ := pr["extra_meta"].(map[string]any)
	if em == nil {
		em = map[string]any{}
	}
	target := str(d["target_path"])
	if target == "" {
		target = str(d["source_path"])
	}
	var dur any = nil
	a, aok := parseISO(firstNonEmpty(str(d["started_at"]), str(d["created_at"])))
	b, bok := parseISO(str(d["end_at"]))
	if aok && bok {
		dur = b.Sub(a).Seconds()
	}
	poster := str(ir["poster"])
	scrape := str(d["target_path"])
	if scrape == "" {
		scrape = str(d["target_dir"])
	}
	st := int(intval(d["status"]))
	tr := int(intval(d["trigger"]))
	lk := int(intval(d["link_mode"]))
	title := str(d["title"])
	if title == "" {
		title = str(md["Title"])
	}
	res := strings.TrimLeft(str(em["resolution"]), "_")
	return map[string]any{
		"id": d["id"], "number": str(d["number"]), "title": title, "actors": str(d["actors"]),
		"series": str(md["Series"]), "poster": poster,
		"dir": filepath.Dir(target), "file": filepath.Base(target),
		"watch_dir": filepath.Dir(str(d["source_path"])), "scrape_dir": filepath.Dir(scrape), "strm_dir": filepath.Dir(poster),
		"version": map[string]any{
			"resolution": res, "uncensored": truthy(em["is_uncensored"]), "leak": truthy(em["is_uncensored_leak"]),
			"hack": truthy(em["is_uncensored_hack"]), "censored": truthy(em["is_censored"]),
			"ltx": truthy(em["is_ltx"]), "subtitle": truthy(em["has_subtitle"]), "part": str(em["part"]),
		},
		"status": st, "status_text": firstNonEmpty(statusText[st], str(d["status"])),
		"trigger_text": firstNonEmpty(triggerText[tr], str(d["trigger"])),
		"link_text":    firstNonEmpty(linkText[lk], str(d["link_mode"])),
		"subtitle":     truthy(em["has_subtitle"]), "ltx": truthy(em["is_ltx"]),
		"category": catText(pr["category"]), "error": str(d["error_message"]), "duration": dur,
		"created_at": str(d["created_at"]), "started_at": str(d["started_at"]), "end_at": str(d["end_at"]),
	}
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0" && x != "false"
	}
	return false
}

const taskCols = "id,number,title,actors,parse_result,image_result,metadata,status,trigger,link_mode,error_message,target_path,source_path,started_at,end_at,created_at"

func handleTasks(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	where, args, st, f, term := taskWhere(r)
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 30, 1, 60)
	var total int64
	if n, ok := taskTotalCached(st, f, term); ok {
		total = n
	} else if cnt, _ := queryOne(DBFile, "select count(*) as n from task where "+where, args...); cnt != nil {
		total = intval(cnt["n"])
	}
	rows, err := queryMaps(DBFile, "select "+taskCols+" from task where "+where+" order by id desc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		sendErr(w, 500, err.Error())
		return
	}
	items := []map[string]any{}
	for _, x := range rows {
		items = append(items, rowToItem(x))
	}
	sendJSON(w, 200, map[string]any{"total": total, "page": page, "size": size, "items": items})
}

func handleOverview(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	rows, _ := queryMaps(DBFile, "select "+taskCols+" from task order by id desc limit 10")
	recent := []map[string]any{}
	for _, x := range rows {
		recent = append(recent, rowToItem(x))
	}
	sendJSON(w, 200, map[string]any{"stats": getStats(), "disks": disksInfo(), "recent": recent})
}

func handleActresses(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	term := strings.TrimSpace(queryParam(r, "q", ""))
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 48, 1, 96)
	where := []string{"visibility = 'active'"}
	args := []any{}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(canonical_name like ? or aliases like ?)")
		args = append(args, like, like)
	}
	wq := strings.Join(where, " and ")
	cnt, _ := queryOne(DBFile, "select count(*) as n from actress_profile where "+wq, args...)
	rows, err := queryMaps(DBFile, "select id, canonical_name, work_count, avatar_path from actress_profile where "+wq+" order by work_count desc, id asc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		sendErr(w, 500, err.Error())
		return
	}
	items := []map[string]any{}
	for _, x := range rows {
		av := ""
		if str(x["avatar_path"]) != "" {
			av = fmt.Sprintf("/api/avatar?id=%d", intval(x["id"]))
		}
		items = append(items, map[string]any{"id": x["id"], "name": str(x["canonical_name"]), "work_count": x["work_count"], "avatar": av})
	}
	sendJSON(w, 200, map[string]any{"total": intval(cnt["n"]), "page": page, "size": size, "items": items})
}

func handleLogs(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	lvl := queryParam(r, "level", "all")
	tid := strings.TrimSpace(queryParam(r, "task_id", ""))
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 50, 1, 200)
	where := []string{"1=1"}
	args := []any{}
	if lvl == "Error" || lvl == "Warn" || lvl == "Info" {
		where = append(where, "level = ?")
		args = append(args, lvl)
	}
	if tid != "" {
		if n, err := strconv.Atoi(tid); err == nil {
			where = append(where, "task_id = ?")
			args = append(args, n)
		}
	}
	rows, err := queryMaps(DBFile, "select id, task_id, stage, level, message from log where "+strings.Join(where, " and ")+" order by id desc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		sendErr(w, 500, err.Error())
		return
	}
	items := []map[string]any{}
	for _, x := range rows {
		items = append(items, map[string]any{"id": x["id"], "task_id": x["task_id"], "stage": x["stage"], "level": x["level"], "message": x["message"]})
	}
	sendJSON(w, 200, map[string]any{"items": items, "page": page, "size": size, "has_more": len(items) == size})
}

func handleAvatar(w http.ResponseWriter, r *http.Request) {
	if mdcOnlyGuard(w) {
		return
	}
	aid, err := strconv.Atoi(queryParam(r, "id", "0"))
	if err != nil {
		sendErr(w, 400, "bad id")
		return
	}
	row, _ := queryOne(DBFile, "select avatar_path from actress_profile where id = ?", aid)
	if row == nil || str(row["avatar_path"]) == "" {
		http.Error(w, "not found", 404)
		return
	}
	hp := filepath.Join(ActorPhotos, filepath.Base(str(row["avatar_path"])))
	if !fileExists(hp) {
		http.Error(w, "not found", 404)
		return
	}
	serveFile(w, r, hp)
}

func resolveMappedFile(p string) (string, bool) {
	if p == "" || strings.Contains(p, "\x00") {
		return "", false
	}
	for _, m := range PathMap {
		if !strings.HasPrefix(p, m[0]) {
			continue
		}
		root := strings.TrimRight(m[1], "/")
		if rr, err := filepath.EvalSymlinks(root); err == nil && rr != "" {
			root = rr
		}
		hp := m[1] + p[len(m[0]):]
		rp, err := filepath.EvalSymlinks(hp)
		if err != nil || rp == "" {
			return "", false
		}
		if rp == root || strings.HasPrefix(rp, root+"/") {
			return rp, true
		}
		return "", false
	}
	return "", false
}

func handleImg(w http.ResponseWriter, r *http.Request) {
	p := queryParam(r, "p", "")
	rp, ok := resolveMappedFile(p)
	if !ok || !fileExists(rp) {
		http.Error(w, "not found", 404)
		return
	}
	lower := strings.ToLower(rp)
	if !(strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".webp") || strings.HasSuffix(lower, ".gif")) {
		http.Error(w, "not found", 404)
		return
	}
	serveFile(w, r, rp)
}

func handleHomeMdcLatest(w http.ResponseWriter, r *http.Request) {
	if !features.Mdc {
		sendJSON(w, 200, map[string]any{"items": []any{}, "ts": float64(time.Now().Unix()), "disabled": true})
		return
	}
	limit, _ := strconv.Atoi(queryParam(r, "limit", "18"))
	sendJSON(w, 200, homeMdcLatest(limit))
}

func homeMdcLatest(limit int) map[string]any {
	if limit < 4 {
		limit = 4
	}
	if limit > 30 {
		limit = 30
	}
	homeMdcCache.Lock()
	if homeMdcCache.v != nil && time.Since(homeMdcCache.at) < time.Minute {
		v := homeMdcCache.v
		homeMdcCache.Unlock()
		items := v["items"].([]map[string]any)
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "ts": v["ts"]}
	}
	homeMdcCache.Unlock()
	P := mdcScrapePrefix()
	rows, _ := queryMaps(DBFile, "select id, number, title, image_result, target_path, created_at from task where status=2 and image_result is not null and image_result != '' order by id desc limit 300")
	items := []map[string]any{}
	for _, x := range rows {
		ir := jsonObj(str(x["image_result"]))
		p := str(ir["poster"])
		if p == "" {
			continue
		}
		hp, ok := hostPath(p)
		if !ok || !fileExists(hp) {
			continue
		}
		lib := ""
		tp := str(x["target_path"])
		if strings.HasPrefix(tp, P) && len(tp) > len(P) {
			lib = "小姐姐" + tp[len(P):len(P)+1]
		}
		ca := str(x["created_at"])
		tm := ""
		if len(ca) >= 16 {
			tm = strings.Replace(ca[5:16], "T", " ", 1)
		}
		items = append(items, map[string]any{
			"id": x["id"], "number": str(x["number"]), "title": str(x["title"]), "lib": lib,
			"time": tm, "poster": "/img?p=" + urlQ(p),
		})
		if len(items) >= 30 {
			break
		}
	}
	full := map[string]any{"items": items, "ts": float64(time.Now().Unix())}
	homeMdcCache.Lock()
	homeMdcCache.v = full
	homeMdcCache.at = time.Now()
	homeMdcCache.Unlock()
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "ts": full["ts"]}
}

func mdcTask(tid string) (map[string]any, int, string) {
	code, text := mdcCall("GET", "/api/tasks/"+tid, nil)
	var d map[string]any
	if json.Unmarshal([]byte(text), &d) != nil {
		return nil, code, text
	}
	return d, code, text
}

func handleMdcTask(w http.ResponseWriter, r *http.Request) {
	tid := queryParam(r, "id", "")
	if !tidRe.MatchString(tid) {
		sendErr(w, 400, "bad id")
		return
	}
	d, code, text := mdcTask(tid)
	if d == nil {
		sendJSON(w, 502, map[string]any{"error": fmt.Sprintf("MDC 返回 %d", code)})
		return
	}
	_ = text
	sendJSON(w, 200, d)
}

func handleMdcJob(w http.ResponseWriter, r *http.Request) {
	jid := queryParam(r, "id", "")
	if !tidRe.MatchString(jid) {
		sendErr(w, 400, "bad id")
		return
	}
	code, text := mdcCall("GET", "/api/manual-jobs/"+jid, nil)
	var d map[string]any
	if json.Unmarshal([]byte(text), &d) != nil {
		sendJSON(w, 502, map[string]any{"error": fmt.Sprintf("MDC 返回 %d", code)})
		return
	}
	sendJSON(w, 200, d)
}

func handleAction(w http.ResponseWriter, r *http.Request) {
	if !features.Mdc {
		sendJSON(w, 409, map[string]any{"error": "mdc disabled", "code": "mdc_disabled"})
		return
	}
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	act := str(req["action"])
	rawIDs := req["ids"]
	if rawIDs == nil && req["id"] != nil {
		rawIDs = []any{req["id"]}
	}
	ids := []int64{}
	if arr, ok := rawIDs.([]any); ok {
		for _, x := range arr {
			ids = append(ids, intval(x))
			if len(ids) >= 200 {
				break
			}
		}
	}
	if len(ids) == 0 {
		sendErr(w, 400, "no ids")
		return
	}
	switch act {
	case "delete":
		out := []map[string]any{}
		deleted := int64(0)
		for _, tid := range ids {
			code, text := mdcCall("DELETE", fmt.Sprintf("/api/tasks/%d", tid), nil)
			j := jsonObj(text)
			n := intval(j["deleted_task_count"])
			if n == 0 {
				n = intval(j["total_count"])
			}
			deleted += n
			if len(text) > 300 {
				text = text[:300]
			}
			out = append(out, map[string]any{"id": tid, "code": code, "deleted": n, "body": text})
		}
		statsCache.Lock()
		statsCache.at = time.Time{}
		statsCache.Unlock()
		mdcDirsCache.Lock()
		mdcDirsCache.at = time.Time{}
		mdcDirsCache.Unlock()
		bad := []map[string]any{}
		for _, o := range out {
			if intval(o["code"]) >= 400 {
				bad = append(bad, o)
			}
		}
		code := 200
		if len(bad) > 0 {
			code = 207
		}
		sendJSON(w, code, map[string]any{"deleted": deleted, "results": out, "failed": bad})
	case "retranslate", "reorganize":
		path := "/api/tasks/retranslate"
		if act == "reorganize" {
			path = "/api/tasks/reorganize"
		}
		code, text := mdcCall("POST", path, map[string]any{"task_ids": ids})
		statsCache.Lock()
		statsCache.at = time.Time{}
		statsCache.Unlock()
		if text == "" {
			text = "{}"
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(code)
		w.Write([]byte(text))
	case "restart", "stop":
		out := []map[string]any{}
		for _, tid := range ids {
			path := fmt.Sprintf("/api/tasks/%d/restart", tid)
			if act == "stop" {
				path = fmt.Sprintf("/api/tasks/%d/stop", tid)
			}
			code, text := mdcCall("POST", path, map[string]any{})
			if len(text) > 300 {
				text = text[:300]
			}
			out = append(out, map[string]any{"id": tid, "code": code, "body": text})
		}
		statsCache.Lock()
		statsCache.at = time.Time{}
		statsCache.Unlock()
		bad := []map[string]any{}
		for _, o := range out {
			if intval(o["code"]) >= 400 {
				bad = append(bad, o)
			}
		}
		code := 200
		if len(bad) > 0 {
			code = 207
		}
		sendJSON(w, code, map[string]any{"results": out, "failed": bad})
	default:
		sendErr(w, 400, "unknown action")
	}
}

var _ = os.Stat

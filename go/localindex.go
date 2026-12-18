package main

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// ---------------- 本地索引（Emby 之外的增量索引） ----------------

var (
	idxDB      *sql.DB
	idxMu      sync.Mutex
	idxReady   bool
	idxVersion int64

	embyPathMu    sync.RWMutex
	embyPathCache map[string]bool
	embyPathReady bool
	watchErrLogs  int32
)

func initLocalIndex() {
	if idxReady {
		return
	}
	path := IndexDBPath
	if path == "" {
		path = envOr("MMA_INDEX_DB", filepath.Join(DataDir, "mma_index.db"))
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		log.Printf("[index] open failed: %v", err)
		return
	}
	db.SetMaxOpenConns(1)
	schema := `
CREATE TABLE IF NOT EXISTS local_items(
  id TEXT PRIMARY KEY,
  lib TEXT,
  name TEXT,
  path TEXT,
  host_path TEXT,
  folder TEXT,
  date_created INTEGER,
  mtime INTEGER,
  num TEXT,
  overview TEXT,
  year TEXT,
  premiere TEXT,
  studio TEXT,
  runtime TEXT,
  size INTEGER,
  width INTEGER,
  height INTEGER,
  has_poster INTEGER,
  has_overview INTEGER,
  updated_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_local_lib_date ON local_items(lib, date_created DESC);
CREATE INDEX IF NOT EXISTS idx_local_folder ON local_items(folder);
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT);
`
	if _, err := db.Exec(schema); err != nil {
		log.Printf("[index] schema failed: %v", err)
		db.Close()
		return
	}
	idxDB = db
	idxReady = true
	log.Printf("[index] ready: %s", path)
}

func idxQueryMaps(query string, args ...any) []map[string]any {
	if !idxReady || idxDB == nil {
		return nil
	}
	rows, err := idxDB.Query(query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			continue
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				m[c] = string(b)
			} else {
				m[c] = vals[i]
			}
		}
		out = append(out, m)
	}
	return out
}

func localItemRow(iid string) map[string]any {
	if !idxReady || idxDB == nil {
		return nil
	}
	rows := idxQueryMaps("select * from local_items where id=?", iid)
	if len(rows) == 0 {
		return nil
	}
	it := rows[0]
	container := ""
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(str(it["path"]))), ".")
	if ext != "" && ext != "strm" {
		container = ext
	}
	return map[string]any{
		"Id": str(it["id"]), "Name": str(it["name"]), "Path": str(it["path"]),
		"Overview": str(it["overview"]), "ProductionYear": str(it["year"]),
		"PremiereDate": str(it["premiere"]), "RunTimeTicks": int64(0),
		"Images": "", "Width": intval(it["width"]), "Height": intval(it["height"]),
		"Size": intval(it["size"]), "Container": container,
		"DateCreated": intval(it["date_created"]), "HostPath": str(it["host_path"]),
		"Folder": str(it["folder"]), "Local": true,
	}
}

func localItemExists(iid string) bool {
	if !idxReady || idxDB == nil {
		return false
	}
	rows := idxQueryMaps("select id from local_items where id=?", iid)
	return len(rows) > 0
}

func loadEmbyPaths() {
	if !embyDBOK() {
		embyPathMu.Lock()
		embyPathReady = true
		embyPathMu.Unlock()
		return
	}
	rows, err := queryMaps(EmbyDB, "select Path from MediaItems where type=5")
	if err != nil {
		return
	}
	m := make(map[string]bool, len(rows))
	for _, r := range rows {
		m[str(r["Path"])] = true
	}
	embyPathMu.Lock()
	embyPathCache = m
	embyPathReady = true
	embyPathMu.Unlock()
	log.Printf("[index] loaded %d emby paths", len(m))
}

func embyHasPath(p string) bool {
	embyPathMu.RLock()
	ready := embyPathReady
	m := embyPathCache
	if ready {
		hit := m[p]
		embyPathMu.RUnlock()
		return hit
	}
	embyPathMu.RUnlock()
	if !embyDBOK() {
		return false
	}
	r, err := queryOne(EmbyDB, "select 1 as x from MediaItems where type=5 and Path=? limit 1", p)
	return err == nil && r != nil
}

func hostToEmbyPath(hp string) string {
	if EmbyMediaHost != "" && strings.HasPrefix(hp, EmbyMediaHost) {
		return EmbyMediaPrefix + hp[len(EmbyMediaHost):]
	}
	return hp
}

func libraryHostRoot(l Library) string {
	if l.Source == "emby" {
		return strings.TrimRight(mediaHostFile(l.Path), "/")
	}
	return strings.TrimRight(resolveHostPath(l.Path), "/")
}

func libForHostFolder(folder string) *Library {
	var best *Library
	bestLen := 0
	for _, l := range getLibraries() {
		root := libraryHostRoot(l)
		if root == "" {
			continue
		}
		if folder == root || strings.HasPrefix(folder, root+"/") {
			if len(root) > bestLen {
				ll := l
				best = &ll
				bestLen = len(root)
			}
		}
	}
	return best
}

func localItemID(lib, folder string) string {
	rel := folder
	if l := libForHostFolder(folder); l != nil {
		root := libraryHostRoot(*l)
		if r, err := filepath.Rel(root, folder); err == nil {
			rel = r
		}
	}
	sum := sha1.Sum([]byte(lib + "|" + rel))
	return hex.EncodeToString(sum[:])
}

// indexFolder 扫描一个影片目录并写入本地索引；返回是否新增/更新。
func indexFolder(folder string, emit bool) bool {
	if !idxReady || idxDB == nil {
		return false
	}
	folder = filepath.Clean(folder)
	lib := libForHostFolder(folder)
	if lib == nil {
		return false
	}
	ents, err := os.ReadDir(folder)
	if err != nil {
		return false
	}
	names := make([]string, 0, len(ents))
	videos := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
		if isVideo(e.Name()) {
			videos = append(videos, e.Name())
		}
	}
	if len(videos) == 0 {
		return false
	}
	sort.Strings(videos)
	base := filepath.Base(folder)
	primary := videos[0]
	for _, v := range videos {
		stem := strings.TrimSuffix(v, filepath.Ext(v))
		if strings.EqualFold(stem, base) {
			primary = v
			break
		}
	}
	if strings.Contains(strings.ToUpper(primary), "LTX") {
		for _, v := range videos {
			if !strings.Contains(strings.ToUpper(v), "LTX") {
				primary = v
				break
			}
		}
	}
	primaryHost := filepath.Join(folder, primary)
	displayPath := hostToEmbyPath(primaryHost)
	if embyHasPath(displayPath) {
		// Emby 已经有这条，删除本地重复索引
		idxDB.Exec("delete from local_items where folder=?", folder)
		return false
	}
	nfo := nfoFull(folder)
	name := firstNonEmpty(str(nfo["title"]), base)
	num := firstNonEmpty(str(nfo["num"]), numOf(name), numOf(base))
	date := int64(0)
	for _, n := range names {
		if st, err := os.Stat(filepath.Join(folder, n)); err == nil {
			if mt := st.ModTime().Unix(); mt > date {
				date = mt
			}
		}
	}
	if date == 0 {
		date = time.Now().Unix()
	}
	var size int64
	if st, err := os.Stat(primaryHost); err == nil {
		if !strings.HasSuffix(strings.ToLower(primaryHost), ".strm") {
			size = st.Size()
		}
	}
	poster := findPoster(folder, names) != ""
	overview := strings.TrimSpace(firstNonEmpty(str(nfo["plot"]), str(nfo["outline"])))
	hasOv := 0
	if overview != "" {
		hasOv = 1
	}
	hasPoster := 0
	if poster {
		hasPoster = 1
	}
	id := localItemID(lib.Name, folder)
	now := time.Now().Unix()
	// 跳过未变化条目
	if rows := idxQueryMaps("select mtime, updated_at from local_items where id=?", id); len(rows) > 0 && intval(rows[0]["mtime"]) == date {
		return false
	}
	idxMu.Lock()
	_, err = idxDB.Exec(`insert into local_items
 (id,lib,name,path,host_path,folder,date_created,mtime,num,overview,year,premiere,studio,runtime,size,width,height,has_poster,has_overview,updated_at)
 values (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 on conflict(id) do update set
 lib=excluded.lib,name=excluded.name,path=excluded.path,host_path=excluded.host_path,folder=excluded.folder,
 date_created=excluded.date_created,mtime=excluded.mtime,num=excluded.num,overview=excluded.overview,
 year=excluded.year,premiere=excluded.premiere,studio=excluded.studio,runtime=excluded.runtime,size=excluded.size,
 width=excluded.width,height=excluded.height,has_poster=excluded.has_poster,has_overview=excluded.has_overview,updated_at=excluded.updated_at`,
		id, lib.Name, name, displayPath, primaryHost, folder, date, date, num, overview,
		str(nfo["year"]), str(nfo["premiered"]), str(nfo["studio"]), str(nfo["runtime"]),
		size, 0, 0, hasPoster, hasOv, now)
	idxMu.Unlock()
	if err != nil {
		log.Printf("[index] upsert %s: %v", folder, err)
		return false
	}
	idxVersion++
	invalidateCaches()
	if emit {
		sseBroadcast("item", map[string]any{
			"action": "added", "id": id, "lib": lib.Name, "num": num, "name": name,
			"folder": folder, "ts": now,
		})
	}
	log.Printf("[index] %s %s (%s)", id, name, lib.Name)
	return true
}

func idxDeleteFolder(folder string) int {
	if !idxReady || idxDB == nil {
		return 0
	}
	rows := idxQueryMaps("select id, lib, num, name from local_items where folder=? or folder like ?", folder, strings.TrimRight(folder, "/")+"/%")
	if len(rows) == 0 {
		return 0
	}
	idxMu.Lock()
	res, err := idxDB.Exec("delete from local_items where folder=? or folder like ?", folder, strings.TrimRight(folder, "/")+"/%")
	idxMu.Unlock()
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		idxVersion++
		invalidateCaches()
		for _, r := range rows {
			sseBroadcast("item", map[string]any{
				"action": "removed", "id": str(r["id"]), "lib": str(r["lib"]),
				"num": str(r["num"]), "name": str(r["name"]), "folder": folder, "ts": time.Now().Unix(),
			})
		}
	}
	return int(n)
}

// ---------------- SSE ----------------

var (
	sseMu      sync.Mutex
	sseClients = map[chan string]struct{}{}
)

func sseBroadcast(event string, payload any) {
	b, _ := json.Marshal(payload)
	msg := fmt.Sprintf("event: %s\ndata: %s\n\n", event, string(b))
	sseMu.Lock()
	for ch := range sseClients {
		select {
		case ch <- msg:
		default:
		}
	}
	sseMu.Unlock()
}

func handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		sendErr(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := make(chan string, 64)
	sseMu.Lock()
	sseClients[ch] = struct{}{}
	sseMu.Unlock()
	defer func() {
		sseMu.Lock()
		delete(sseClients, ch)
		sseMu.Unlock()
	}()
	fmt.Fprintf(w, ": connected\nretry: 3000\n\n")
	fl.Flush()
	tk := time.NewTicker(25 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			fmt.Fprint(w, msg)
			fl.Flush()
		case <-tk.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// ---------------- watcher ----------------

func startLocalWatcher() {
	if catalogOn {
		return
	}
	initLocalIndex()
	go func() {
		loadEmbyPaths()
		initialIndexScan()
	}()
	go func() {
		w, err := fsnotify.NewWatcher()
		if err != nil {
			log.Printf("[watch] init failed: %v", err)
			return
		}
		defer w.Close()
		for _, l := range getLibraries() {
			root := libraryHostRoot(l)
			if root == "" || !dirExists(root) {
				continue
			}
			addWatchDepth(w, root, 0, 3)
		}
		log.Printf("[watch] started")
		timers := map[string]*time.Timer{}
		var tmu sync.Mutex
		schedule := func(p string) {
			tmu.Lock()
			if t, ok := timers[p]; ok {
				t.Reset(450 * time.Millisecond)
			} else {
				timers[p] = time.AfterFunc(450*time.Millisecond, func() {
					tmu.Lock()
					delete(timers, p)
					tmu.Unlock()
					processWatchPath(p)
				})
			}
			tmu.Unlock()
		}
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename|fsnotify.Remove) == 0 {
					continue
				}
				if ev.Op&fsnotify.Create != 0 {
					if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
						addWatchDepth(w, ev.Name, 0, 3)
						schedule(ev.Name)
						continue
					}
				}
				if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
					schedule(ev.Name)
					continue
				}
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					schedule(ev.Name)
				} else {
					schedule(filepath.Dir(ev.Name))
				}
			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				log.Printf("[watch] error: %v", err)
			}
		}
	}()
}

func addWatchDepth(w *fsnotify.Watcher, root string, depth, maxDepth int) {
	if depth > maxDepth {
		return
	}
	if dirExists(root) {
		if err := w.Add(root); err != nil {
			if n := atomic.AddInt32(&watchErrLogs, 1); n <= 5 {
				log.Printf("[catalog] watch add %s: %v", root, err)
			}
		}
	}
	if depth == maxDepth {
		return
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() {
			addWatchDepth(w, filepath.Join(root, e.Name()), depth+1, maxDepth)
		}
	}
}

func dirHasVideo(folder string) bool {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() && isVideo(e.Name()) {
			return true
		}
	}
	return false
}

func processWatchPath(p string) {
	p = filepath.Clean(p)
	if catalogOn && catalogDB != nil {
		catalogProcessPath(p)
	}
	if !dirExists(p) {
		// 文件被删：检查父目录是否还有视频
		parent := filepath.Dir(p)
		if libForHostFolder(parent) != nil && !dirHasVideo(parent) {
			idxDeleteFolder(parent)
		}
		// 目录被删：清掉该目录及子目录的本地索引
		idxDeleteFolder(p)
		return
	}
	if dirHasVideo(p) {
		indexFolder(p, true)
		return
	}
	// 目录刚创建或移动进来：最多向下找 3 层
	walkDepth(p, 0, 3, func(d string) {
		if dirHasVideo(d) {
			indexFolder(d, true)
		}
	})
}

func walkDepth(root string, depth, maxDepth int, fn func(string)) {
	fn(root)
	if depth >= maxDepth {
		return
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() {
			walkDepth(filepath.Join(root, e.Name()), depth+1, maxDepth, fn)
		}
	}
}

// scanTree 单次 ReadDir 的递归扫描：每个目录只读一次，减少启动扫描的 IO/CPU。
func scanTree(dir string, lastScan int64, added *int) {
	if lastScan > 0 {
		if st, err := os.Stat(dir); err == nil && st.ModTime().Unix() < lastScan-120 {
			return
		}
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	hasVid := false
	subs := []string{}
	for _, e := range ents {
		if e.IsDir() {
			subs = append(subs, filepath.Join(dir, e.Name()))
		} else if isVideo(e.Name()) {
			hasVid = true
		}
	}
	if hasVid {
		if indexFolder(dir, false) {
			*added++
		}
		return
	}
	for _, s := range subs {
		scanTree(s, lastScan, added)
	}
}

func idxMeta(k string) string {
	rows := idxQueryMaps("select v from meta where k=?", k)
	if len(rows) == 0 {
		return ""
	}
	return str(rows[0]["v"])
}

func idxSetMeta(k, v string) {
	idxMu.Lock()
	idxDB.Exec("insert into meta(k,v) values(?,?) on conflict(k) do update set v=excluded.v", k, v)
	idxMu.Unlock()
}

// initialIndexScan 启动后后台扫一遍目录，补上服务停机期间新增的内容。
// 第一次全量；之后只看 mtime 晚于上次扫描时间（减 2 分钟）的目录，启动几乎不耗 CPU。
func initialIndexScan() {
	if !idxReady {
		return
	}
	start := time.Now()
	lastScan, _ := strconv.ParseInt(idxMeta("last_scan"), 10, 64)
	nowUnix := time.Now().Unix()
	if lastScan == 0 {
		// 首次启动只看最近 14 天新增/改动的目录，避免一上来全盘扫 20 万目录吃 CPU
		lastScan = nowUnix - 14*86400
	}
	added := 0
	for _, l := range getLibraries() {
		root := libraryHostRoot(l)
		if root == "" || !dirExists(root) {
			continue
		}
		scanTree(root, lastScan, &added)
	}
	idxSetMeta("last_scan", strconv.FormatInt(time.Now().Unix(), 10))
	log.Printf("[index] scan done: last=%d added=%d in %s", lastScan, added, time.Since(start).Round(time.Millisecond))
	if added > 0 {
		sseBroadcast("item", map[string]any{"action": "sync", "count": added, "ts": time.Now().Unix()})
	}
}

// 给其他模块用的本地列表查询
func localHomeItems(libname string, limit int) []map[string]any {
	if !idxReady || idxDB == nil {
		return nil
	}
	if limit <= 0 {
		limit = 24
	}
	rows := idxQueryMaps("select id,name,path,date_created,num,lib from local_items where lib=? order by date_created desc limit ?", libname, limit)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		ts := intval(r["date_created"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		out = append(out, map[string]any{
			"id": str(r["id"]), "name": str(r["name"]), "lib": libname, "date": date,
			"num":    firstNonEmpty(str(r["num"]), numOf(str(r["name"]))),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", str(r["id"])),
		})
	}
	return out
}

func localAllItems(limit int) []map[string]any {
	if !idxReady || idxDB == nil {
		return nil
	}
	if limit <= 0 {
		limit = 400
	}
	rows := idxQueryMaps("select id,name,path,date_created,num,lib from local_items order by date_created desc limit ?", limit)
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		ts := intval(r["date_created"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		out = append(out, map[string]any{
			"id": str(r["id"]), "name": str(r["name"]), "lib": str(r["lib"]), "date": date,
			"num":    firstNonEmpty(str(r["num"]), numOf(str(r["name"]))),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", str(r["id"])),
			"path":   str(r["path"]),
		})
	}
	return out
}

func localItemTotal() int {
	if !idxReady || idxDB == nil {
		return 0
	}
	rows := idxQueryMaps("select count(*) as n from local_items")
	if len(rows) > 0 {
		return int(intval(rows[0]["n"]))
	}
	return 0
}

func localLibCounts() map[string][3]int64 {
	out := map[string][3]int64{}
	if !idxReady || idxDB == nil {
		return out
	}
	rows := idxQueryMaps("select lib, count(*) as c, sum(case when has_poster=0 then 1 else 0 end) as np, sum(case when has_overview=0 then 1 else 0 end) as no from local_items group by lib")
	for _, r := range rows {
		out[str(r["lib"])] = [3]int64{intval(r["c"]), intval(r["np"]), intval(r["no"])}
	}
	return out
}

func invalidateCaches() {
	homeLibMu.Lock()
	homeLib = map[string]homeLibCache{}
	homeLibMu.Unlock()
	homeLatestCache.Lock()
	homeLatestCache.at = time.Time{}
	homeLatestCache.val = nil
	homeLatestCache.Unlock()
	itemsCacheMu.Lock()
	itemsCache = map[itemsCacheKey]itemsCacheEntry{}
	itemsCacheMu.Unlock()
	embyOvCache.Lock()
	embyOvCache.at = time.Time{}
	embyOvCache.val = nil
	embyOvCache.Unlock()
	verCacheMu.Lock()
	verCache = map[string]verCacheEntry{}
	verCacheMu.Unlock()
	libScanMu.Lock()
	libScan = map[string]libScanEntry{}
	libScanMu.Unlock()
}

// localListItems 给 /api/emby/items 用的本地增量列表
func localListItems(lib, filter, term string) []map[string]any {
	if !idxReady || idxDB == nil {
		return nil
	}
	rows := idxQueryMaps("select * from local_items order by date_created desc limit 500")
	lowTerm := strings.ToLower(term)
	out := []map[string]any{}
	for _, r := range rows {
		if lib != "" && str(r["lib"]) != lib {
			continue
		}
		nm := str(r["name"])
		path := str(r["path"])
		if lowTerm != "" && !strings.Contains(strings.ToLower(nm), lowTerm) && !strings.Contains(strings.ToLower(path), lowTerm) {
			continue
		}
		hasPoster := intval(r["has_poster"]) > 0
		hasOv := intval(r["has_overview"]) > 0
		switch filter {
		case "any":
			if hasPoster && hasOv {
				continue
			}
		case "overview":
			if hasOv {
				continue
			}
		case "poster":
			if hasPoster {
				continue
			}
		}
		folder := str(r["folder"])
		out = append(out, map[string]any{
			"id": str(r["id"]), "name": nm, "path": path, "folder": folder,
			"lib": str(r["lib"]), "num": firstNonEmpty(str(r["num"]), numOf(nm)),
			"has_poster": hasPoster, "has_overview": hasOv,
			"has_nfo": hasOv, "has_poster_file": hasPoster,
			"mdc_id": nil, "mdc_number": "",
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", str(r["id"])),
			"local":  true,
		})
	}
	return out
}

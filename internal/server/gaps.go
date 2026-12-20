package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

func gapInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		var n int64
		fmt.Sscanf(x, "%d", &n)
		return n
	}
	return 0
}

func gapStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// 查缺补漏工作台：只读 catalog 索引库 + 只读 mdc_ng.db 任务索引。
// 统计在 Go 内用 MDC 索引 + catalog JAV 条目扫一遍算出来；
// “未关联 MDC / 已关联 / 任务失败”的筛选列表才按需把 MDC 索引落到 catalog 库的两张小表里走 SQL。
// 不改 mdc_ng.db，也不自动创建 MDC 任务。

const (
	gapJavCond    = "(l.root_path like '%/R+18/JAV/%' or l.root_path like '%/R+18/JAV' or l.root_path like '%/大洋马%' or l.root_path like '%/洋马%' or l.name like '%洋马%' or l.root_path like '%/黄果%' or l.name like '%黄果%')"
	gapRelExpr    = "(case when instr(i.rel_dir,'#')>0 then substr(i.rel_dir,1,instr(i.rel_dir,'#')-1) else i.rel_dir end)"
	gapLinkedCond = "(exists(select 1 from mdc_rel r where r.rel=l.name||'/'||" + gapRelExpr + ") or (i.num!='' and exists(select 1 from mdc_num n where n.num=upper(trim(i.num)))))"
	gapFailedCond = "(exists(select 1 from mdc_rel r where r.rel=l.name||'/'||" + gapRelExpr + " and r.status in (-1,-2)) or (i.num!='' and exists(select 1 from mdc_num n where n.num=upper(trim(i.num)) and n.status in (-1,-2))))"
)

const (
	gapSnapshotTTL   = 10 * time.Minute
	gapItemsCacheTTL = 5 * time.Minute
	gapItemsCacheMax = 64
)

type gapSnapshot struct {
	idx   *gapMdcIndex
	stats map[string]any
	at    time.Time
	stale bool
}

var gapSnap = struct {
	sync.RWMutex
	cur        *gapSnapshot
	refreshing bool
	again      bool
}{}

var gapBuildMu sync.Mutex

var gapTablesMu struct {
	sync.Mutex
	ready bool
}

type gapItemsCacheEntry struct {
	at  time.Time
	val map[string]any
}

var gapItemsCache = struct {
	sync.Mutex
	entries map[string]gapItemsCacheEntry
}{}

type gapTaskInfo struct {
	id     int64
	status int
	errMsg string
}

type gapMdcIndex struct {
	rel         map[string]gapTaskInfo
	num         map[string]gapTaskInfo
	failedTasks int64
}

func gapCacheClear() {
	gapItemsCache.Lock()
	gapItemsCache.entries = nil
	gapItemsCache.Unlock()
	gapSnap.Lock()
	has := gapSnap.cur != nil
	if has {
		gapSnap.cur.stale = true
	}
	if gapSnap.refreshing {
		gapSnap.again = true
	}
	gapSnap.Unlock()
	if has {
		gapTriggerRefresh(false)
	}
}

// gapRelFromTarget 从 MDC target_path 推出 catalog 的 rel_dir。
func gapRelFromTarget(tp string) string {
	tp = strings.TrimSpace(tp)
	if tp == "" {
		return ""
	}
	for _, mark := range []string{"/待整理/刮削中/刮削目录/", "/R+18/JAV/"} {
		i := strings.Index(tp, mark)
		if i < 0 {
			continue
		}
		rest := strings.Trim(tp[i+len(mark):], "/")
		if rest == "" {
			return ""
		}
		if j := strings.LastIndex(rest, "/"); j > 0 {
			return rest[:j]
		}
		return ""
	}
	return ""
}

func (s *Server) gapBuildMdcIndex() *gapMdcIndex {
	idx := &gapMdcIndex{rel: map[string]gapTaskInfo{}, num: map[string]gapTaskInfo{}}
	if !s.mdcEnabled() || s.cfg.MdcDB == "" {
		return idx
	}
	db, err := s.mdcDB()
	if err != nil {
		log.Printf("[gaps] mdc db: %v", err)
		return idx
	}
	non2 := map[int64]gapTaskInfo{}
	rows, err := queryMaps(db, "select id,status,error_message from task where status < 2 or status > 2")
	if err == nil && rows != nil {
		for _, r := range rows {
			st := int(gapInt(r["status"]))
			info := gapTaskInfo{status: st, errMsg: gapStr(r["error_message"])}
			non2[gapInt(r["id"])] = info
			if st == -1 || st == -2 {
				idx.failedTasks++
			}
		}
	} else {
		log.Printf("[gaps] mdc non2 query: %v", err)
		return idx
	}
	rows, err = queryMaps(db, "select id,target_path from task where target_path is not null and target_path != ''")
	if err == nil && rows != nil {
		for _, r := range rows {
			id := gapInt(r["id"])
			rel := gapRelFromTarget(gapStr(r["target_path"]))
			if rel == "" {
				continue
			}
			if cur, ok := idx.rel[rel]; !ok || id > cur.id {
				info := gapTaskInfo{id: id, status: 2}
				if x, ok := non2[id]; ok {
					info.status, info.errMsg = x.status, x.errMsg
				}
				idx.rel[rel] = info
			}
		}
	} else {
		log.Printf("[gaps] mdc rel query: %v", err)
	}
	rows, err = queryMaps(db, "select id,normalized_number from task where normalized_number is not null")
	if err == nil && rows != nil {
		for _, r := range rows {
			id := gapInt(r["id"])
			nn := strings.ToUpper(strings.TrimSpace(gapStr(r["normalized_number"])))
			if nn == "" {
				continue
			}
			if cur, ok := idx.num[nn]; !ok || id > cur.id {
				info := gapTaskInfo{id: id, status: 2}
				if x, ok := non2[id]; ok {
					info.status, info.errMsg = x.status, x.errMsg
				}
				idx.num[nn] = info
			}
		}
	} else {
		log.Printf("[gaps] mdc num query: %v", err)
	}
	return idx
}

func gapTriggerRefresh(force bool) {
	gapSnap.Lock()
	if gapSnap.refreshing {
		gapSnap.Unlock()
		return
	}
	cur := gapSnap.cur
	if !force && cur != nil && !cur.stale && time.Since(cur.at) < gapSnapshotTTL {
		gapSnap.Unlock()
		return
	}
	gapSnap.refreshing = true
	gapSnap.Unlock()
	go gapDoRefresh()
}

func gapDoRefresh() {
	for {
		snap := func() *gapSnapshot {
			gapBuildMu.Lock()
			defer gapBuildMu.Unlock()
			return gapBuildSnapshot()
		}()
		gapSnap.Lock()
		gapSnap.cur = snap
		if gapSnap.again {
			gapSnap.again = false
			gapSnap.refreshing = true
			gapSnap.Unlock()
			continue
		}
		gapSnap.refreshing = false
		gapSnap.Unlock()
		return
	}
}

func gapBuildSnapshot() *gapSnapshot {
	start := time.Now()
	s := currentGapServer()
	if s == nil {
		return &gapSnapshot{stats: map[string]any{"ts": time.Now().Unix()}, at: time.Now()}
	}
	idx := s.gapBuildMdcIndex()
	stats := s.gapComputeStats(idx)
	s.gapSyncMdcTablesFor(idx)
	snap := &gapSnapshot{idx: idx, stats: stats, at: time.Now()}
	log.Printf("[gaps] snapshot built in %s", time.Since(start).Round(time.Millisecond))
	return snap
}

// currentGapServer is set by the handler before triggering refreshes so the
// background builder can reach the catalog without threading a parameter.
var gapServerMu sync.RWMutex
var gapServer *Server

func currentGapServer() *Server {
	gapServerMu.RLock()
	defer gapServerMu.RUnlock()
	return gapServer
}

func setGapServer(s *Server) {
	gapServerMu.Lock()
	gapServer = s
	gapServerMu.Unlock()
}

func gapGetSnapshot(force bool) *gapSnapshot {
	gapSnap.RLock()
	cur := gapSnap.cur
	gapSnap.RUnlock()
	if cur == nil {
		gapTriggerRefresh(true)
		for i := 0; i < 6000; i++ {
			time.Sleep(50 * time.Millisecond)
			gapSnap.RLock()
			cur = gapSnap.cur
			gapSnap.RUnlock()
			if cur != nil {
				return cur
			}
		}
		return &gapSnapshot{stats: map[string]any{"ts": time.Now().Unix()}, at: time.Now()}
	}
	gapTriggerRefresh(force)
	return cur
}

func gapIsRefreshing() bool {
	gapSnap.RLock()
	defer gapSnap.RUnlock()
	return gapSnap.refreshing
}

func (s *Server) gapEnsureTables() {
	c := s.catUsable()
	if c == nil {
		return
	}
	_, _ = c.db.Exec(`create table if not exists mdc_rel(rel text primary key, task_id integer, status integer, error text)`)
	_, _ = c.db.Exec(`create table if not exists mdc_num(num text primary key, task_id integer, status integer, error text)`)
}

func (s *Server) gapSyncMdcTablesFor(idx *gapMdcIndex) {
	c := s.catUsable()
	if c == nil || idx == nil {
		return
	}
	gapTablesMu.Lock()
	defer gapTablesMu.Unlock()
	s.gapEnsureTables()
	tx, err := c.db.Begin()
	if err != nil {
		log.Printf("[gaps] begin: %v", err)
		return
	}
	defer tx.Rollback()
	_, _ = tx.Exec("delete from mdc_rel")
	_, _ = tx.Exec("delete from mdc_num")
	insRel, err := tx.Prepare("insert or replace into mdc_rel(rel,task_id,status,error) values(?,?,?,?)")
	if err != nil {
		return
	}
	for rel, info := range idx.rel {
		_, _ = insRel.Exec(rel, info.id, info.status, info.errMsg)
	}
	insRel.Close()
	insNum, err := tx.Prepare("insert or replace into mdc_num(num,task_id,status,error) values(?,?,?,?)")
	if err != nil {
		return
	}
	for nn, info := range idx.num {
		_, _ = insNum.Exec(nn, info.id, info.status, info.errMsg)
	}
	insNum.Close()
	if err := tx.Commit(); err != nil {
		log.Printf("[gaps] commit: %v", err)
		return
	}
	gapTablesMu.ready = true
}

func (s *Server) gapCount(q string, args ...any) int64 {
	c := s.catUsable()
	if c == nil {
		return 0
	}
	var n int64
	if err := c.db.QueryRow(q, args...).Scan(&n); err != nil {
		log.Printf("[gaps] count: %v", err)
	}
	return n
}

func (s *Server) gapComputeStats(idx *gapMdcIndex) map[string]any {
	if idx == nil {
		idx = &gapMdcIndex{rel: map[string]gapTaskInfo{}, num: map[string]gapTaskInfo{}}
	}
	c := s.catUsable()
	if c == nil {
		return map[string]any{"ts": time.Now().Unix()}
	}
	var total, noPoster, noOverview, missingAny int64
	_ = c.db.QueryRow(`select count(*),
		coalesce(sum(case when i.has_poster=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_overview=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_poster=0 or i.has_overview=0 then 1 else 0 end),0)
		from item i join library l on l.id=i.library_id where i.deleted_at=0 and l.enabled=1`).Scan(&total, &noPoster, &noOverview, &missingAny)

	var javTotal, linked, failed int64
	rows, err := c.db.Query(`select coalesce(i.num,''), l.name, coalesce(i.rel_dir,'')
		from item i join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1 and ` + gapJavCond)
	if err == nil {
		for rows.Next() {
			var num, lib, rel string
			if rows.Scan(&num, &lib, &rel) != nil {
				continue
			}
			javTotal++
			key := lib + "/" + itemFolderRel(rel)
			hit, ok := idx.rel[key]
			if !ok {
				nn := strings.ToUpper(strings.TrimSpace(num))
				if nn != "" {
					hit, ok = idx.num[nn]
				}
			}
			if ok {
				linked++
				if hit.status == -1 || hit.status == -2 {
					failed++
				}
			}
		}
		rows.Close()
	}
	return map[string]any{
		"total":           total,
		"no_poster":       noPoster,
		"no_overview":     noOverview,
		"missing_any":     missingAny,
		"jav_total":       javTotal,
		"mdc_linked":      linked,
		"mdc_unlinked":    javTotal - linked,
		"mdc_failed":      failed,
		"mdc_task_failed": idx.failedTasks,
		"ts":              time.Now().Unix(),
	}
}

func gapStats(force bool) map[string]any {
	snap := gapGetSnapshot(force)
	out := make(map[string]any, len(snap.stats)+3)
	for k, v := range snap.stats {
		out[k] = v
	}
	out["refreshing"] = gapIsRefreshing()
	out["built_at"] = snap.at.Unix()
	return out
}

func gapStatInt(stats map[string]any, key string) int64 {
	switch v := stats[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

func gapItemsCachePut(key string, out map[string]any) {
	gapItemsCache.Lock()
	if gapItemsCache.entries == nil {
		gapItemsCache.entries = map[string]gapItemsCacheEntry{}
	}
	if len(gapItemsCache.entries) >= gapItemsCacheMax {
		gapItemsCache.entries = map[string]gapItemsCacheEntry{}
	}
	gapItemsCache.entries[key] = gapItemsCacheEntry{at: time.Now(), val: out}
	gapItemsCache.Unlock()
}

func (s *Server) gapItems(lib, filter, term string, page, size int) map[string]any {
	key := fmt.Sprintf("%s|%s|%s|%d|%d", lib, filter, term, page, size)
	gapItemsCache.Lock()
	if e, ok := gapItemsCache.entries[key]; ok && time.Since(e.at) < gapItemsCacheTTL {
		val := e.val
		gapItemsCache.Unlock()
		return val
	}
	gapItemsCache.Unlock()
	var snap *gapSnapshot
	if strings.HasPrefix(filter, "mdc_") {
		setGapServer(s)
		snap = gapGetSnapshot(false)
	}
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	if lib != "" {
		where = append(where, "l.name=?")
		args = append(args, lib)
	}
	switch filter {
	case "poster":
		where = append(where, "i.has_poster=0")
	case "overview":
		where = append(where, "i.has_overview=0")
	case "any":
		where = append(where, "(i.has_poster=0 or i.has_overview=0)")
	case "mdc_unlinked":
		where = append(where, gapJavCond, "not "+gapLinkedCond)
	case "mdc_linked":
		where = append(where, gapJavCond, gapLinkedCond)
	case "mdc_failed":
		where = append(where, gapJavCond, gapFailedCond)
	}
	ftsFrom := "item i join library l on l.id=i.library_id"
	if term != "" {
		if len([]rune(term)) >= 3 {
			q := `"` + strings.ReplaceAll(term, `"`, "") + `"`
			ftsFrom = "item_fts f cross join item i on i.id=f.rowid cross join library l on l.id=i.library_id"
			where = append(where, "f.item_fts match ?")
			args = append(args, q)
		} else {
			like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
			where = append(where, "(i.title like ? or i.num like ?)")
			args = append(args, like, like)
		}
	}
	wq := strings.Join(where, " and ")
	var total int64
	override := int64(-1)
	hasStats := false
	if snap != nil {
		_, hasStats = snap.stats["total"]
	}
	if snap != nil && hasStats && lib == "" && term == "" {
		switch filter {
		case "mdc_unlinked":
			override = gapStatInt(snap.stats, "mdc_unlinked")
		case "mdc_linked":
			override = gapStatInt(snap.stats, "mdc_linked")
		case "mdc_failed":
			override = gapStatInt(snap.stats, "mdc_failed")
		}
	}
	if override >= 0 {
		total = override
		if total == 0 {
			out := map[string]any{"total": int64(0), "page": page, "size": size, "items": []map[string]any{}, "filter": filter}
			gapItemsCachePut(key, out)
			return out
		}
	} else {
		total = s.gapCount("select count(*) from "+ftsFrom+" where "+wq, args...)
	}
	c := s.catUsable()
	if c == nil {
		return map[string]any{"total": 0, "page": page, "size": size, "items": []map[string]any{}, "filter": filter}
	}
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := c.queryMaps(`select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from `+ftsFrom+` where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, c.catalogItemMap(r))
	}
	out := map[string]any{"total": total, "page": page, "size": size, "items": items, "filter": filter}
	gapItemsCachePut(key, out)
	return out
}

func (s *Server) handleGapStats(w http.ResponseWriter, r *http.Request) {
	if s.catUsable() == nil {
		writeJSON(w, 503, map[string]any{"error": "catalog not ready"})
		return
	}
	setGapServer(s)
	writeJSON(w, 200, gapStats(firstOr(r.URL.Query(), "refresh", "") == "1"))
}

func (s *Server) handleGapItems(w http.ResponseWriter, r *http.Request) {
	if s.catUsable() == nil {
		writeJSON(w, 503, map[string]any{"error": "catalog not ready"})
		return
	}
	setGapServer(s)
	lib := strings.TrimSpace(firstOr(r.URL.Query(), "lib", ""))
	f := firstOr(r.URL.Query(), "filter", "any")
	switch f {
	case "all", "poster", "overview", "any", "mdc_unlinked", "mdc_linked", "mdc_failed":
	default:
		f = "any"
	}
	term := strings.TrimSpace(firstOr(r.URL.Query(), "q", ""))
	page := parseClampedInt(firstOr(r.URL.Query(), "page", ""), 1, 1, 100000)
	size := parseClampedInt(firstOr(r.URL.Query(), "size", ""), 30, 1, 60)
	writeJSON(w, 200, s.gapItems(lib, f, term, page, size))
}

// ---- batch re-scrape queue ----

type gapBatchItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Num        string `json:"num"`
	MDCId      int64  `json:"mdc_id,omitempty"`
	Action     string `json:"action"`
	Reason     string `json:"reason,omitempty"`
	TaskStatus int    `json:"task_status,omitempty"`
	StartedAt  int64  `json:"started_at,omitempty"`
	FinishedAt int64  `json:"finished_at,omitempty"`
}

type gapBatchJob struct {
	ID         string         `json:"id"`
	Lib        string         `json:"lib"`
	Filter     string         `json:"filter"`
	Q          string         `json:"q"`
	Limit      int            `json:"limit"`
	Matched    int            `json:"matched"`
	DryRun     bool           `json:"dry_run"`
	Status     string         `json:"status"`
	Total      int            `json:"total"`
	Done       int            `json:"done"`
	Running    int            `json:"running"`
	Submitted  int            `json:"submitted"`
	Rescanned  int            `json:"rescanned"`
	Skipped    int            `json:"skipped"`
	Failed     int            `json:"failed"`
	StartedAt  int64          `json:"started_at"`
	FinishedAt int64          `json:"finished_at"`
	Items      []gapBatchItem `json:"items"`
	Error      string         `json:"error,omitempty"`
}

var gapBatchMu sync.Mutex
var gapBatchJobs = map[string]*gapBatchJob{}
var gapBatchOrder []string
var gapBatchSeq int64

func gapBatchSnapshotLocked(j *gapBatchJob) gapBatchJob {
	cp := *j
	cp.Items = append([]gapBatchItem(nil), j.Items...)
	return cp
}

func gapBatchUpdate(id string, fn func(*gapBatchJob)) {
	gapBatchMu.Lock()
	defer gapBatchMu.Unlock()
	if j := gapBatchJobs[id]; j != nil {
		fn(j)
	}
}

func gapBatchPruneLocked() {
	const keep = 20
	for len(gapBatchOrder) > keep {
		old := gapBatchOrder[0]
		if j := gapBatchJobs[old]; j != nil && j.Status == "running" {
			return
		}
		delete(gapBatchJobs, old)
		gapBatchOrder = gapBatchOrder[1:]
	}
}

func gapBatchStatusOf(it map[string]any) (int, bool) {
	if it["mdc_status"] == nil || gapStr(it["mdc_status"]) == "" {
		return 0, false
	}
	return int(gapInt(it["mdc_status"])), true
}

func (s *Server) mdcCall(method, path string, payload any) (int, string) {
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, strings.TrimRight(s.cfg.MdcAPI, "/")+path, body)
	if err != nil {
		return 502, `{"error":"bad mdc url"}`
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		s.emit("error", "mdc", "mdc.unreachable", "MDC 后端不可达: "+err.Error(), map[string]any{"method": method, "path": path})
		b, _ := json.Marshal(map[string]any{"error": "MDC 后端不可达: " + err.Error()})
		return 502, string(b)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (s *Server) mdcTaskIDForItem(pub string) (int64, string, string) {
	c := s.catUsable()
	if c == nil {
		return 0, "", "item not found"
	}
	rows := c.queryMaps(`select mf.host_path from item i join media_file mf on mf.item_id=i.id
		where i.public_id=? order by mf.is_primary desc, mf.id limit 1`, pub)
	if len(rows) == 0 {
		return 0, "", "item has no media file"
	}
	hp := gapStr(rows[0]["host_path"])
	if hp == "" {
		return 0, "", "item has no media file"
	}
	rel := gapRelFromTarget(hp)
	if rel == "" {
		return 0, "", "没有匹配到 MDC 任务"
	}
	db, err := s.mdcDB()
	if err != nil {
		return 0, "", "没有匹配到 MDC 任务"
	}
	rows, err = queryMaps(db, "select id,target_path from task where target_path like ? order by id desc limit 1", "%/"+rel+"/%")
	if err != nil || len(rows) == 0 {
		return 0, "", "没有匹配到 MDC 任务"
	}
	id := gapInt(rows[0]["id"])
	return id, gapStr(rows[0]["target_path"]), ""
}

func (s *Server) gapStartBatch(lib, filter, q string, limit int, dryRun bool) (gapBatchJob, int, string) {
	if !s.mdcEnabled() || s.cfg.MdcDB == "" {
		return gapBatchJob{}, 400, "MDCNG 未启用"
	}
	if filter == "" {
		filter = "mdc_failed"
	}
	switch filter {
	case "all", "poster", "overview", "any", "mdc_linked", "mdc_failed":
	default:
		return gapBatchJob{}, 400, "该筛选不支持批量重刮"
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	gapBatchMu.Lock()
	for _, id := range gapBatchOrder {
		if j := gapBatchJobs[id]; j != nil && j.Status == "running" &&
			j.Lib == lib && j.Filter == filter && j.Q == q {
			gapBatchMu.Unlock()
			return gapBatchJob{}, 409, "已有相同条件的批量任务进行中"
		}
	}
	gapBatchMu.Unlock()

	d := s.gapItems(lib, filter, q, 1, limit)
	raw, _ := d["items"].([]map[string]any)
	items := make([]gapBatchItem, 0, len(raw))
	for _, it := range raw {
		gi := gapBatchItem{ID: gapStr(it["id"]), Name: gapStr(it["name"]), Num: gapStr(it["num"])}
		if mid := gapInt(it["mdc_id"]); mid > 0 {
			gi.MDCId = mid
		}
		st, hasSt := gapBatchStatusOf(it)
		hp := gapStr(it["path"])
		switch {
		case gapStr(it["mdc_state"]) != "linked" || gi.MDCId == 0:
			gi.Action, gi.Reason = "skipped", "未关联 MDC 任务"
		case hasSt && (st == 0 || st == 1 || st == 3 || st == 4):
			gi.Action, gi.Reason = "skipped", "MDC 任务处理中"
		case hp == "" || !fileExists(hp):
			gi.Action, gi.Reason = "skipped", "源文件不存在"
		case dryRun:
			gi.Action = "planned"
		default:
			gi.Action = "queued"
		}
		items = append(items, gi)
	}
	gapBatchMu.Lock()
	gapBatchSeq++
	id := fmt.Sprintf("b%d", time.Now().UnixNano())
	job := &gapBatchJob{
		ID: id, Lib: lib, Filter: filter, Q: q, Limit: limit,
		Matched: int(gapInt(d["total"])), DryRun: dryRun, Status: "done",
		Total: len(items), Items: items, StartedAt: time.Now().Unix(), FinishedAt: time.Now().Unix(),
	}
	if !dryRun {
		job.Status = "running"
		job.FinishedAt = 0
	}
	gapBatchJobs[id] = job
	gapBatchOrder = append(gapBatchOrder, id)
	gapBatchPruneLocked()
	cp := gapBatchSnapshotLocked(job)
	gapBatchMu.Unlock()
	if !dryRun {
		go s.gapRunBatch(id)
	}
	return cp, 200, ""
}

func (s *Server) gapRunBatch(id string) {
	gapBatchMu.Lock()
	j := gapBatchJobs[id]
	if j == nil {
		gapBatchMu.Unlock()
		return
	}
	items := append([]gapBatchItem(nil), j.Items...)
	gapBatchMu.Unlock()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range items {
		it := &items[i]
		if it.Action != "queued" {
			gapBatchUpdate(id, func(j *gapBatchJob) { j.Skipped++; j.Done++ })
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			tid, _, errMsg := s.mdcTaskIDForItem(it.ID)
			if tid == 0 {
				gapBatchUpdate(id, func(j *gapBatchJob) {
					it.Action, it.Reason = "failed", errMsg
					j.Failed++
					j.Done++
					j.Items = replaceBatchItem(j.Items, *it)
				})
				return
			}
			gapBatchUpdate(id, func(j *gapBatchJob) {
				it.MDCId = tid
				it.StartedAt = time.Now().Unix()
				j.Running++
				j.Items = replaceBatchItem(j.Items, *it)
			})
			code, text := s.mdcCall("POST", fmt.Sprintf("/api/tasks/%d/restart", tid), map[string]any{})
			gapBatchUpdate(id, func(j *gapBatchJob) {
				j.Running--
				j.Done++
				it.FinishedAt = time.Now().Unix()
				if code >= 400 {
					it.Action, it.Reason = "failed", fmt.Sprintf("MDC 返回 %d: %s", code, text)
					j.Failed++
				} else {
					it.Action = "rescanned"
					j.Submitted++
					j.Rescanned++
				}
				j.Items = replaceBatchItem(j.Items, *it)
			})
		}()
	}
	wg.Wait()
	gapBatchUpdate(id, func(j *gapBatchJob) {
		j.Status = "done"
		j.FinishedAt = time.Now().Unix()
	})
	gapCacheClear()
}

func replaceBatchItem(items []gapBatchItem, it gapBatchItem) []gapBatchItem {
	for i := range items {
		if items[i].ID == it.ID {
			items[i] = it
			return items
		}
	}
	return items
}

func (s *Server) handleGapBatchRestart(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	lib := gapStr(req["lib"])
	filter := gapStr(req["filter"])
	if filter == "" {
		filter = "mdc_failed"
	}
	q := gapStr(req["q"])
	limit := int(gapInt(req["limit"]))
	if limit <= 0 {
		limit = 50
	}
	dryRun := req["dry_run"] == true
	job, code, msg := s.gapStartBatch(lib, filter, q, limit, dryRun)
	if code != 200 {
		writeJSON(w, code, map[string]any{"error": msg})
		return
	}
	writeJSON(w, 200, job)
}

func (s *Server) handleGapBatchStatus(w http.ResponseWriter, r *http.Request) {
	id := firstOr(r.URL.Query(), "id", "")
	gapBatchMu.Lock()
	defer gapBatchMu.Unlock()
	if id != "" {
		j := gapBatchJobs[id]
		if j == nil {
			writeJSON(w, 404, map[string]any{"error": "job not found"})
			return
		}
		writeJSON(w, 200, gapBatchSnapshotLocked(j))
		return
	}
	out := make([]gapBatchJob, 0, len(gapBatchOrder))
	for i := len(gapBatchOrder) - 1; i >= 0; i-- {
		if j := gapBatchJobs[gapBatchOrder[i]]; j != nil {
			out = append(out, gapBatchSnapshotLocked(j))
		}
	}
	writeJSON(w, 200, map[string]any{"jobs": out})
}

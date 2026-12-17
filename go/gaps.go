package main

import (
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// 查缺补漏工作台：只读 catalog 索引库 + 只读 mdc_ng.db 任务索引。
// 统计在 Go 内用 MDC 索引 + catalog JAV 条目扫一遍算出来；
// “未关联 MDC / 已关联 / 任务失败”的筛选列表才按需把 MDC 索引落到 catalog 库的两张小表里走 SQL。
// 不改 mdc_ng.db，也不自动创建 MDC 任务。

const (
	gapJavCond    = "(l.root_path like '%/R+18/JAV/%' or l.root_path like '%/R+18/JAV')"
	gapRelExpr    = "(case when instr(i.rel_dir,'#')>0 then substr(i.rel_dir,1,instr(i.rel_dir,'#')-1) else i.rel_dir end)"
	gapLinkedCond = "(exists(select 1 from mdc_rel r where r.rel=l.name||'/'||" + gapRelExpr + ") or (i.num!='' and exists(select 1 from mdc_num n where n.num=upper(trim(i.num)))))"
	gapFailedCond = "(exists(select 1 from mdc_rel r where r.rel=l.name||'/'||" + gapRelExpr + " and r.status in (-1,-2)) or (i.num!='' and exists(select 1 from mdc_num n where n.num=upper(trim(i.num)) and n.status in (-1,-2))))"
)

var gapStatsCache = struct {
	sync.Mutex
	at  time.Time
	val map[string]any
}{}

var gapIndexCache = struct {
	sync.Mutex
	at  time.Time
	idx *gapMdcIndex
}{}

var gapTablesSync = struct {
	sync.Mutex
	ok bool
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
	gapStatsCache.Lock()
	gapStatsCache.at = time.Time{}
	gapStatsCache.val = nil
	gapStatsCache.Unlock()
	gapIndexCache.Lock()
	gapIndexCache.at = time.Time{}
	gapIndexCache.idx = nil
	gapIndexCache.Unlock()
	gapTablesSync.Lock()
	gapTablesSync.ok = false
	gapTablesSync.Unlock()
}

// gapRelFromTarget 从 MDC target_path 推出 catalog 的 rel_dir。
// 普通刮削 target 在 /av/.../刮削目录/<rel_dir>/<file>；
// 原地整理（link_mode=3）target 在 /av1/R+18/JAV/<rel_dir>/<file>。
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

func gapBuildMdcIndex() *gapMdcIndex {
	idx := &gapMdcIndex{rel: map[string]gapTaskInfo{}, num: map[string]gapTaskInfo{}}
	if !features.Mdc || DBFile == "" {
		return idx
	}
	non2 := map[int64]gapTaskInfo{}
	if rows, err := queryMaps(DBFile, "select id,status,error_message from task where status < 2 or status > 2"); err == nil {
		for _, r := range rows {
			st := int(intval(r["status"]))
			info := gapTaskInfo{status: st, errMsg: str(r["error_message"])}
			non2[intval(r["id"])] = info
			if st == -1 || st == -2 {
				idx.failedTasks++
			}
		}
	} else {
		log.Printf("[gaps] mdc non2 query: %v", err)
		return idx
	}
	db, err := poolDB(DBFile)
	if err != nil {
		log.Printf("[gaps] mdc pool: %v", err)
		return idx
	}
	rows, err := db.Query("select id,target_path from task where target_path is not null and target_path != ''")
	if err == nil {
		for rows.Next() {
			var id int64
			var tp string
			if rows.Scan(&id, &tp) != nil {
				continue
			}
			rel := gapRelFromTarget(tp)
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
		rows.Close()
	} else {
		log.Printf("[gaps] mdc rel query: %v", err)
	}
	rows, err = db.Query("select id,normalized_number from task where normalized_number is not null")
	if err == nil {
		for rows.Next() {
			var id int64
			var nn string
			if rows.Scan(&id, &nn) != nil {
				continue
			}
			nn = normalizeMdcNumber(nn)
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
		rows.Close()
	} else {
		log.Printf("[gaps] mdc num query: %v", err)
	}
	return idx
}

func gapGetMdcIndex(force bool) *gapMdcIndex {
	gapIndexCache.Lock()
	if !force && gapIndexCache.idx != nil && time.Since(gapIndexCache.at) < 60*time.Second {
		idx := gapIndexCache.idx
		gapIndexCache.Unlock()
		return idx
	}
	gapIndexCache.Unlock()
	idx := gapBuildMdcIndex()
	gapIndexCache.Lock()
	gapIndexCache.at = time.Now()
	gapIndexCache.idx = idx
	gapIndexCache.Unlock()
	gapTablesSync.Lock()
	gapTablesSync.ok = false
	gapTablesSync.Unlock()
	return idx
}

func gapEnsureTables() {
	if catalogDB == nil {
		return
	}
	_, _ = catalogDB.Exec(`create table if not exists mdc_rel(rel text primary key, task_id integer, status integer, error text)`)
	_, _ = catalogDB.Exec(`create table if not exists mdc_num(num text primary key, task_id integer, status integer, error text)`)
}

// gapSyncMdcTables 仅在需要按 MDC 状态筛选列表时调用；统计走内存索引。
func gapSyncMdcTables() {
	if catalogDB == nil {
		return
	}
	gapEnsureTables()
	idx := gapGetMdcIndex(false)
	gapTablesSync.Lock()
	defer gapTablesSync.Unlock()
	if gapTablesSync.ok {
		return
	}
	tx, err := catalogDB.Begin()
	if err != nil {
		log.Printf("[gaps] begin: %v", err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.Exec("delete from mdc_rel"); err != nil {
		log.Printf("[gaps] clear rel: %v", err)
		return
	}
	if _, err := tx.Exec("delete from mdc_num"); err != nil {
		log.Printf("[gaps] clear num: %v", err)
		return
	}
	insRel, err := tx.Prepare("insert or replace into mdc_rel(rel,task_id,status,error) values(?,?,?,?)")
	if err != nil {
		log.Printf("[gaps] prep rel: %v", err)
		return
	}
	for rel, info := range idx.rel {
		_, _ = insRel.Exec(rel, info.id, info.status, info.errMsg)
	}
	insRel.Close()
	insNum, err := tx.Prepare("insert or replace into mdc_num(num,task_id,status,error) values(?,?,?,?)")
	if err != nil {
		log.Printf("[gaps] prep num: %v", err)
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
	gapTablesSync.ok = true
}

func gapCount(q string, args ...any) int64 {
	if catalogDB == nil {
		return 0
	}
	var n int64
	if err := catalogDB.QueryRow(q, args...).Scan(&n); err != nil {
		log.Printf("[gaps] count: %v", err)
	}
	return n
}

func gapStats(force bool) map[string]any {
	gapStatsCache.Lock()
	if !force && gapStatsCache.val != nil && time.Since(gapStatsCache.at) < 60*time.Second {
		v := gapStatsCache.val
		gapStatsCache.Unlock()
		return v
	}
	gapStatsCache.Unlock()

	idx := gapGetMdcIndex(force)
	var total, noPoster, noOverview, missingAny int64
	_ = catalogDB.QueryRow(`select count(*),
		coalesce(sum(case when i.has_poster=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_overview=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_poster=0 or i.has_overview=0 then 1 else 0 end),0)
		from item i join library l on l.id=i.library_id where i.deleted_at=0 and l.enabled=1`).Scan(&total, &noPoster, &noOverview, &missingAny)

	var javTotal, linked, failed int64
	rows, err := catalogDB.Query(`select coalesce(i.num,''), l.name, coalesce(i.rel_dir,'')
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
				nn := normalizeMdcNumber(num)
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
	} else {
		log.Printf("[gaps] jav scan: %v", err)
	}

	out := map[string]any{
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
	gapStatsCache.Lock()
	gapStatsCache.at = time.Now()
	gapStatsCache.val = out
	gapStatsCache.Unlock()
	return out
}

func gapItems(lib, filter, term string, page, size int) map[string]any {
	if strings.HasPrefix(filter, "mdc_") {
		gapStats(false)
		gapSyncMdcTables()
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
	if term != "" {
		if len([]rune(term)) >= 3 {
			q := `"` + strings.ReplaceAll(term, `"`, "") + `"`
			where = append(where, "i.id in (select rowid from item_fts where item_fts match ?)")
			args = append(args, q)
		} else {
			like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
			where = append(where, "(i.title like ? or i.num like ?)")
			args = append(args, like, like)
		}
	}
	wq := strings.Join(where, " and ")
	total := gapCount("select count(*) from item i join library l on l.id=i.library_id where "+wq, args...)
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := catalogQueryMaps(`select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from item i join library l on l.id=i.library_id where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, catalogItemMap(r))
	}
	return map[string]any{"total": total, "page": page, "size": size, "items": items, "filter": filter}
}

func handleGapStats(w http.ResponseWriter, r *http.Request) {
	if catalogDB == nil {
		sendErr(w, 503, "catalog not ready")
		return
	}
	sendJSON(w, 200, gapStats(queryParam(r, "refresh", "") == "1"))
}

func handleGapItems(w http.ResponseWriter, r *http.Request) {
	if catalogDB == nil {
		sendErr(w, 503, "catalog not ready")
		return
	}
	lib := strings.TrimSpace(queryParam(r, "lib", ""))
	f := queryParam(r, "filter", "any")
	switch f {
	case "all", "poster", "overview", "any", "mdc_unlinked", "mdc_linked", "mdc_failed":
	default:
		f = "any"
	}
	term := strings.TrimSpace(queryParam(r, "q", ""))
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 30, 1, 60)
	sendJSON(w, 200, gapItems(lib, f, term, page, size))
}

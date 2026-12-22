package server

import (
	"fmt"
	"log"
	"mma/internal/mdc"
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

// gapStore holds all per-server gap-workbench state. It used to be package
// globals, which made multiple Server instances share caches and batch jobs.
type gapStore struct {
	snapMu     sync.RWMutex
	cur        *gapSnapshot
	refreshing bool
	again      bool

	buildMu sync.Mutex

	tablesMu    sync.Mutex
	tablesReady bool

	itemsMu sync.Mutex
	items   map[string]gapItemsCacheEntry

	batchMu    sync.Mutex
	batchJobs  map[string]*gapBatchJob
	batchOrder []string
	batchSeq   int64
}

type gapItemsCacheEntry struct {
	at  time.Time
	val map[string]any
}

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

func (s *Server) gapCacheClear() {
	s.gap.itemsMu.Lock()
	s.gap.items = nil
	s.gap.itemsMu.Unlock()
	s.gap.snapMu.Lock()
	has := s.gap.cur != nil
	if has {
		s.gap.cur.stale = true
	}
	if s.gap.refreshing {
		s.gap.again = true
	}
	s.gap.snapMu.Unlock()
	if has {
		s.gapTriggerRefresh(false)
	}
}

// gapRelFromTarget 从 MDC target_path 推出 catalog 的 rel_dir。
func gapRelFromTarget(tp string) string { return mdc.RelFromTarget(tp) }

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

func (s *Server) gapTriggerRefresh(force bool) {
	s.gap.snapMu.Lock()
	if s.gap.refreshing {
		s.gap.snapMu.Unlock()
		return
	}
	cur := s.gap.cur
	if !force && cur != nil && !cur.stale && time.Since(cur.at) < gapSnapshotTTL {
		s.gap.snapMu.Unlock()
		return
	}
	s.gap.refreshing = true
	s.gap.snapMu.Unlock()
	go s.gapDoRefresh()
}

func (s *Server) gapDoRefresh() {
	for {
		snap := func() *gapSnapshot {
			s.gap.buildMu.Lock()
			defer s.gap.buildMu.Unlock()
			return s.gapBuildSnapshot()
		}()
		s.gap.snapMu.Lock()
		s.gap.cur = snap
		if s.gap.again {
			s.gap.again = false
			s.gap.refreshing = true
			s.gap.snapMu.Unlock()
			continue
		}
		s.gap.refreshing = false
		s.gap.snapMu.Unlock()
		return
	}
}

func (s *Server) gapBuildSnapshot() *gapSnapshot {
	start := time.Now()
	idx := s.gapBuildMdcIndex()
	stats := s.gapComputeStats(idx)
	s.gapSyncMdcTablesFor(idx)
	snap := &gapSnapshot{idx: idx, stats: stats, at: time.Now()}
	log.Printf("[gaps] snapshot built in %s", time.Since(start).Round(time.Millisecond))
	return snap
}

func (s *Server) gapGetSnapshot(force bool) *gapSnapshot {
	s.gap.snapMu.RLock()
	cur := s.gap.cur
	s.gap.snapMu.RUnlock()
	if cur == nil {
		s.gapTriggerRefresh(true)
		for i := 0; i < 6000; i++ {
			time.Sleep(50 * time.Millisecond)
			s.gap.snapMu.RLock()
			cur = s.gap.cur
			s.gap.snapMu.RUnlock()
			if cur != nil {
				return cur
			}
		}
		return &gapSnapshot{stats: map[string]any{"ts": time.Now().Unix()}, at: time.Now()}
	}
	s.gapTriggerRefresh(force)
	return cur
}

func (s *Server) gapIsRefreshing() bool {
	s.gap.snapMu.RLock()
	defer s.gap.snapMu.RUnlock()
	return s.gap.refreshing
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
	s.gap.tablesMu.Lock()
	defer s.gap.tablesMu.Unlock()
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
	s.gap.tablesReady = true
}

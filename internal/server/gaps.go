package server

import (
	"log"
	"mma/internal/catalog"
	"mma/internal/mdc"
	"sync"
	"time"
)

// 查缺补漏工作台：只读 catalog 索引库 + 只读 mdc_ng.db 任务索引。
// 统计在 Go 内用 MDC 索引 + catalog JAV 条目扫一遍算出来；
// “未关联 MDC / 已关联 / 任务失败”的筛选列表才按需把 MDC 索引落到 catalog 库的两张小表里走 SQL。
// 不改 mdc_ng.db，也不自动创建 MDC 任务。

const (
	gapJavCond    = catalog.GapJavCond
	gapRelExpr    = catalog.GapRelExpr
	gapLinkedCond = catalog.GapLinkedCond
	gapFailedCond = catalog.GapFailedCond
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

type gapTaskInfo = catalog.GapTaskInfo

type gapMdcIndex = catalog.GapMdcIndex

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
	if !s.mdcEnabled() || s.cfg.MdcDB == "" {
		return &gapMdcIndex{Rel: map[string]gapTaskInfo{}, Num: map[string]gapTaskInfo{}}
	}
	db, err := s.mdcDB()
	if err != nil {
		log.Printf("[gaps] mdc db: %v", err)
		return &gapMdcIndex{Rel: map[string]gapTaskInfo{}, Num: map[string]gapTaskInfo{}}
	}
	return catalog.BuildGapIndex(db)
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
	for rel, info := range idx.Rel {
		_, _ = insRel.Exec(rel, info.ID, info.Status, info.ErrMsg)
	}
	insRel.Close()
	insNum, err := tx.Prepare("insert or replace into mdc_num(num,task_id,status,error) values(?,?,?,?)")
	if err != nil {
		return
	}
	for nn, info := range idx.Num {
		_, _ = insNum.Exec(nn, info.ID, info.Status, info.ErrMsg)
	}
	insNum.Close()
	if err := tx.Commit(); err != nil {
		log.Printf("[gaps] commit: %v", err)
		return
	}
	s.gap.tablesReady = true
}

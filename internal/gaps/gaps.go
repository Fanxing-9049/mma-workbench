package gaps

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"mma/internal/catalog"
)

// Deps are the runtime hooks the gap workbench needs from the server.
type Deps struct {
	CatDB            func() *sql.DB
	CatalogItemMap   func(map[string]any) map[string]any
	MdcEnabled       func() bool
	MdcDB            func() (*sql.DB, error)
	MdcTaskIDForItem func(pub string) (int64, string, string)
	MdcCall          func(method, path string, payload any) (int, string)
	FileExists       func(string) bool
	EpisodeFill      func(pub string) (int, string)
	ItemScrape       func(pub string) (int, string)
	WesternSync      func()
	WesternStats     func(*sql.DB) map[string]any
}

const (
	SnapshotTTL   = 10 * time.Minute
	ItemsCacheTTL = 5 * time.Minute
	ItemsCacheMax = 64
	// RefreshDebounce coalesces watcher/western state changes into one
	// background snapshot rebuild instead of rebuilding per file event.
	RefreshDebounce = 30 * time.Second
)

type snapshot struct {
	idx   *catalog.GapMdcIndex
	stats map[string]any
	at    time.Time
	stale bool
}

type itemsCacheEntry struct {
	at  time.Time
	val map[string]any
}

// Service owns all per-server gap-workbench state: snapshot cache, item
// cache and batch jobs. Previously package globals shared across Servers.
type Service struct {
	deps Deps

	snapMu       sync.RWMutex
	cur          *snapshot
	refreshing   bool
	again        bool
	dirty        bool
	refreshTimer *time.Timer
	refreshDelay time.Duration

	buildMu sync.Mutex

	tablesMu    sync.Mutex
	tablesReady bool

	itemsMu sync.Mutex
	items   map[string]itemsCacheEntry

	batchMu    sync.Mutex
	batchJobs  map[string]*BatchJob
	batchOrder []string
	batchSeq   int64
}

// NewService builds a gap workbench bound to deps.
func NewService(d Deps) *Service { return &Service{deps: d} }

func (s *Service) catDB() *sql.DB {
	if s.deps.CatDB == nil {
		return nil
	}
	return s.deps.CatDB()
}

// CacheClear marks the snapshot stale and schedules an immediate refresh.
// Use it for explicit user actions (rescan, scrape, MDC completion).
func (s *Service) CacheClear() { s.invalidate(true) }

// CacheClearDeferred marks caches dirty and coalesces the rebuild after
// RefreshDebounce. Watcher events and western-watch state updates use this so
// a busy scan or western run cannot trigger a rebuild storm.
func (s *Service) CacheClearDeferred() { s.invalidate(false) }

func (s *Service) refreshDelayDuration() time.Duration {
	if s.refreshDelay > 0 {
		return s.refreshDelay
	}
	return RefreshDebounce
}

func (s *Service) invalidate(immediate bool) {
	s.itemsMu.Lock()
	s.items = nil
	s.itemsMu.Unlock()
	s.snapMu.Lock()
	if immediate {
		if s.refreshTimer != nil {
			s.refreshTimer.Stop()
			s.refreshTimer = nil
		}
		s.dirty = false
		has := s.cur != nil
		if has {
			s.cur.stale = true
		}
		if s.refreshing {
			s.again = true
		}
		s.snapMu.Unlock()
		if has {
			s.TriggerRefresh(false)
		}
		return
	}
	s.dirty = true
	if !s.refreshing && s.cur != nil && s.refreshTimer == nil {
		s.refreshTimer = time.AfterFunc(s.refreshDelayDuration(), s.onRefreshTimer)
	}
	s.snapMu.Unlock()
}

func (s *Service) onRefreshTimer() {
	s.snapMu.Lock()
	s.refreshTimer = nil
	if s.refreshing {
		// A build is in flight; doRefresh will see dirty and reschedule.
		s.snapMu.Unlock()
		return
	}
	has := s.cur != nil
	if has {
		s.cur.stale = true
	}
	s.dirty = false
	s.snapMu.Unlock()
	if has {
		s.TriggerRefresh(false)
	}
}

// Close stops any pending debounce timer.
func (s *Service) Close() {
	s.snapMu.Lock()
	if s.refreshTimer != nil {
		s.refreshTimer.Stop()
		s.refreshTimer = nil
	}
	s.dirty = false
	s.snapMu.Unlock()
}

// BuildMdcIndex reads the MDC task table and indexes it by rel_dir / number.
func (s *Service) BuildMdcIndex() *catalog.GapMdcIndex {
	empty := &catalog.GapMdcIndex{Rel: map[string]catalog.GapTaskInfo{}, Num: map[string]catalog.GapTaskInfo{}}
	if s.deps.MdcEnabled != nil && !s.deps.MdcEnabled() {
		return empty
	}
	if s.deps.MdcDB == nil {
		return empty
	}
	db, err := s.deps.MdcDB()
	if err != nil {
		log.Printf("[gaps] mdc db: %v", err)
		return empty
	}
	return catalog.BuildGapIndex(db)
}

// TriggerRefresh starts an async snapshot rebuild when the cache is stale.
func (s *Service) TriggerRefresh(force bool) {
	s.snapMu.Lock()
	if s.refreshing {
		s.snapMu.Unlock()
		return
	}
	cur := s.cur
	if !force && cur != nil && !cur.stale && time.Since(cur.at) < SnapshotTTL {
		s.snapMu.Unlock()
		return
	}
	s.refreshing = true
	s.snapMu.Unlock()
	go s.doRefresh()
}

func (s *Service) doRefresh() {
	for {
		s.snapMu.Lock()
		s.dirty = false
		s.snapMu.Unlock()
		snap := func() *snapshot {
			s.buildMu.Lock()
			defer s.buildMu.Unlock()
			return s.buildSnapshot()
		}()
		s.snapMu.Lock()
		s.cur = snap
		if s.again {
			s.again = false
			s.refreshing = true
			s.snapMu.Unlock()
			continue
		}
		if s.dirty {
			// A watcher/western change arrived while building. Keep the new
			// snapshot usable now and schedule one coalesced rebuild.
			s.dirty = false
			if s.refreshTimer == nil {
				s.refreshTimer = time.AfterFunc(s.refreshDelayDuration(), s.onRefreshTimer)
			}
		}
		s.refreshing = false
		s.snapMu.Unlock()
		return
	}
}

func (s *Service) buildSnapshot() *snapshot {
	start := time.Now()
	idx := s.BuildMdcIndex()
	if s.deps.WesternSync != nil {
		s.deps.WesternSync()
	}
	stats := s.ComputeStats(idx)
	s.SyncMdcTablesFor(idx)
	snap := &snapshot{idx: idx, stats: stats, at: time.Now()}
	log.Printf("[gaps] snapshot built in %s", time.Since(start).Round(time.Millisecond))
	return snap
}

func (s *Service) GetSnapshot(force bool) *snapshot {
	s.snapMu.RLock()
	cur := s.cur
	s.snapMu.RUnlock()
	if cur == nil {
		s.TriggerRefresh(true)
		for i := 0; i < 6000; i++ {
			time.Sleep(50 * time.Millisecond)
			s.snapMu.RLock()
			cur = s.cur
			s.snapMu.RUnlock()
			if cur != nil {
				return cur
			}
		}
		return &snapshot{stats: map[string]any{"ts": time.Now().Unix()}, at: time.Now()}
	}
	s.TriggerRefresh(force)
	return cur
}

// IsRefreshing reports whether a snapshot rebuild is in flight.
func (s *Service) IsRefreshing() bool {
	s.snapMu.RLock()
	defer s.snapMu.RUnlock()
	return s.refreshing
}

// ComputeStats computes the counters for the current snapshot.
func (s *Service) ComputeStats(idx *catalog.GapMdcIndex) map[string]any {
	s.EnsureTables()
	db := s.catDB()
	if db == nil {
		return map[string]any{"ts": time.Now().Unix()}
	}
	out := catalog.ComputeGapStats(db, idx)
	if s.deps.WesternStats != nil {
		for k, v := range s.deps.WesternStats(db) {
			out[k] = v
		}
	}
	return out
}

func (s *Service) ensureTables() {
	db := s.catDB()
	if db == nil {
		return
	}
	_, _ = db.Exec(`create table if not exists mdc_rel(rel text primary key, task_id integer, status integer, error text)`)
	_, _ = db.Exec(`create table if not exists mdc_num(num text primary key, task_id integer, status integer, error text)`)
	_, _ = db.Exec(`create table if not exists western_lib(name text primary key)`)
	_, _ = db.Exec(`create table if not exists western_item(item_id integer primary key, lib text, rel text, state text, error text, state_time real, studio text, base text, matched integer)`)
}

// EnsureTables makes sure the catalog-side lookup tables exist.
func (s *Service) EnsureTables() {
	s.tablesMu.Lock()
	defer s.tablesMu.Unlock()
	if s.tablesReady {
		return
	}
	s.ensureTables()
	s.tablesReady = true
}

// WithTables runs fn with the catalog-side tables created and the table lock held.
func (s *Service) WithTables(fn func(*sql.DB)) {
	s.tablesMu.Lock()
	defer s.tablesMu.Unlock()
	if !s.tablesReady {
		s.ensureTables()
		s.tablesReady = true
	}
	fn(s.catDB())
}

// SyncMdcTablesFor mirrors the MDC index into the catalog-side lookup tables.
func (s *Service) SyncMdcTablesFor(idx *catalog.GapMdcIndex) {
	db := s.catDB()
	if db == nil || idx == nil {
		return
	}
	s.tablesMu.Lock()
	defer s.tablesMu.Unlock()
	s.ensureTables()
	tx, err := db.Begin()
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
	s.tablesReady = true
}

func (s *Service) count(q string, args ...any) int64 {
	db := s.catDB()
	if db == nil {
		return 0
	}
	var n int64
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		log.Printf("[gaps] count: %v", err)
	}
	return n
}

// Stats returns the cached snapshot counters plus freshness metadata.
func (s *Service) Stats(force bool) map[string]any {
	snap := s.GetSnapshot(force)
	out := make(map[string]any, len(snap.stats)+3)
	for k, v := range snap.stats {
		out[k] = v
	}
	out["refreshing"] = s.IsRefreshing()
	out["built_at"] = snap.at.Unix()
	return out
}

// StatInt reads an integer counter out of a stats map.
func StatInt(stats map[string]any, key string) int64 {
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

func (s *Service) itemsCachePut(key string, out map[string]any) {
	s.itemsMu.Lock()
	if s.items == nil {
		s.items = map[string]itemsCacheEntry{}
	}
	if len(s.items) >= ItemsCacheMax {
		s.items = map[string]itemsCacheEntry{}
	}
	s.items[key] = itemsCacheEntry{at: time.Now(), val: out}
	s.itemsMu.Unlock()
}

// Items returns one page of gap-workbench filtered items.
func (s *Service) Items(lib, filter, term string, page, size int) map[string]any {
	key := fmt.Sprintf("%s|%s|%s|%d|%d", lib, filter, term, page, size)
	s.itemsMu.Lock()
	if e, ok := s.items[key]; ok && time.Since(e.at) < ItemsCacheTTL {
		val := e.val
		s.itemsMu.Unlock()
		return val
	}
	s.itemsMu.Unlock()
	s.EnsureTables()
	var snap *snapshot
	if strings.HasPrefix(filter, "mdc_") || strings.HasPrefix(filter, "western_") {
		snap = s.GetSnapshot(false)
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
	case "ep_plot":
		where = append(where, "exists(select 1 from media_file mf where mf.item_id=i.id and (coalesce(mf.season_no,0)>0 or coalesce(mf.episode_no,0)>0) and coalesce(mf.ep_plot,'')='')")
	case "any":
		where = append(where, "(i.has_poster=0 or i.has_overview=0)")
	case "mdc_unlinked":
		where = append(where, catalog.GapJavCond, "not "+catalog.GapLinkedCond)
	case "mdc_linked":
		where = append(where, catalog.GapJavCond, catalog.GapLinkedCond)
	case "mdc_failed":
		where = append(where, catalog.GapJavCond, catalog.GapFailedCond)
	case "western_all":
		where = append(where, "exists(select 1 from western_item w where w.item_id=i.id)")
	case "western_failed":
		where = append(where, "exists(select 1 from western_item w where w.item_id=i.id and w.state in ('failed','rate_limited'))")
	case "western_unknown":
		where = append(where, "exists(select 1 from western_item w where w.item_id=i.id and w.state not in ('done','failed','rate_limited','processing','running','pending','queued'))")
	case "western_missing":
		where = append(where, "exists(select 1 from western_item w where w.item_id=i.id) and (i.has_poster=0 or i.has_overview=0)")
	case "western_done":
		where = append(where, "exists(select 1 from western_item w where w.item_id=i.id and w.state='done')")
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
			override = StatInt(snap.stats, "mdc_unlinked")
		case "mdc_linked":
			override = StatInt(snap.stats, "mdc_linked")
		case "mdc_failed":
			override = StatInt(snap.stats, "mdc_failed")
		}
	}
	if override >= 0 {
		total = override
		if total == 0 {
			out := map[string]any{"total": int64(0), "page": page, "size": size, "items": []map[string]any{}, "filter": filter}
			s.itemsCachePut(key, out)
			return out
		}
	} else {
		total = s.count("select count(*) from "+ftsFrom+" where "+wq, args...)
	}
	db := s.catDB()
	if db == nil {
		return map[string]any{"total": 0, "page": page, "size": size, "items": []map[string]any{}, "filter": filter}
	}
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := catalog.QueryMaps(db, `select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path,
		(select count(*) from media_file mf where mf.item_id=i.id and (coalesce(mf.season_no,0)>0 or coalesce(mf.episode_no,0)>0)) as ep_count,
		(select count(*) from media_file mf where mf.item_id=i.id and (coalesce(mf.season_no,0)>0 or coalesce(mf.episode_no,0)>0) and coalesce(mf.ep_plot,'')='') as ep_no_plot
		from `+ftsFrom+` where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		if s.deps.CatalogItemMap != nil {
			m := s.deps.CatalogItemMap(r)
			m["ep_count"] = catalog.GapInt(r["ep_count"])
			m["ep_no_plot"] = catalog.GapInt(r["ep_no_plot"])
			items = append(items, m)
		} else {
			items = append(items, r)
		}
	}
	out := map[string]any{"total": total, "page": page, "size": size, "items": items, "filter": filter}
	s.itemsCachePut(key, out)
	return out
}

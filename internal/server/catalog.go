package server

import (
	"database/sql"
	"log"
	"mma/internal/catalog"
	"mma/internal/config"
	"mma/internal/store"
	"mma/internal/watch"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// ---------------- Catalog: local media index ----------------
//
// The catalog is a disposable SQLite index over the configured library roots.
// The filesystem is always the source of truth: scans upsert items and
// soft-delete rows that disappeared, and the fsnotify watcher applies the same
// per-folder logic to live changes.

// Catalog holds the SQLite index, scan state and watcher state.
type Catalog struct {
	s       *Server
	db      *sql.DB
	enabled bool
	started time.Time
	ready   chan struct{}
	once    sync.Once

	wq     store.WriteQueue // FIFO queue serializing catalog writes
	scanMu sync.Mutex       // serializes library/folder scans

	stopCh   chan struct{} // closed on Server.Close to stop in-flight scans
	stopOnce sync.Once

	libIDMu sync.Mutex
	libIDs  map[string]int64

	mdcLibMu    sync.RWMutex
	mdcLibCache map[string]bool

	usable int32 // atomic

	statusMu     sync.Mutex
	scanning     bool
	scanLib      string
	lastScanAt   int64
	lastScanErr  string
	lastScanDur  int64
	scannedDirs  int64
	scannedItems int64

	q *catalog.Reader

	watch *watch.Service
}

// ensureCatalog opens the catalog database once. It returns nil when catalog
// support is disabled in configuration.
func (s *Server) ensureCatalog() *Catalog {
	s.catOnce.Do(func() {
		c := &Catalog{
			stopCh:  make(chan struct{}),
			s:       s,
			enabled: s.cfgSnap().CatalogEnabled,
			started: time.Now(),
			ready:   make(chan struct{}),
			libIDs:  map[string]int64{},
		}
		s.cat = c
		c.watch = watch.New(watch.Deps{
			Libraries:       s.getLibraries,
			ResolveHostPath: s.resolveHostPath,
			ScanDir:         func(lib config.Library, dir string) { c.scanFolder(lib, dir, true) },
			IsExtraDir:      isCatalogExtraDir,
			IsSubtitle:      isSubtitleFile,
		}, s.cfgSnap().CatalogWatch)
		if !c.enabled {
			close(c.ready)
			return
		}
		path := s.catalogDBPath()
		store.EnsureDir(path)
		db, err := store.OpenRW(path)
		if err != nil {
			c.lastScanErr = err.Error()
			log.Printf("[catalog] open failed: %v", err)
			close(c.ready)
			return
		}
		c.q = catalog.NewReader(db, func(row map[string]any) map[string]any { return c.catalogItemMap(row) })
		if _, err := db.Exec(catalogSchemaBase); err != nil {
			log.Printf("[catalog] schema failed: %v", err)
			db.Close()
			c.lastScanErr = err.Error()
			close(c.ready)
			return
		}
		if err := ensureCatalogV2Schema(db); err != nil {
			log.Printf("[catalog] v2 schema migration failed: %v", err)
		}
		// The state/RBAC migration may run before the catalog tables exist on a
		// fresh database; apply the catalog-dependent parts again here.
		if err := s.ensureLibraryPublicIDs(db); err != nil {
			log.Printf("[rbac] library public_id migration failed: %v", err)
		}
		if _, err := db.Exec(catalogSchemaFTS); err != nil {
			// Older SQLite builds may lack the trigram tokenizer; fall back to
			// the default SQLite tokenizer so search still works.
			log.Printf("[catalog] fts5 trigram unavailable (%v), using default tokenizer", err)
			if _, err2 := db.Exec(`CREATE VIRTUAL TABLE IF NOT EXISTS item_fts USING fts5(title, num);`); err2 != nil {
				log.Printf("[catalog] fts5 unavailable: %v", err2)
			}
		}
		c.db = db
		log.Printf("[catalog] ready: %s", path)
	})
	return s.cat
}

// StartCatalog opens the catalog, starts the background bootstrap scan and
// starts the fsnotify watcher when enabled. It never blocks the caller.
func (s *Server) StartCatalog() {
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		return
	}
	go c.bootstrap()
	if c.watch.Enabled() {
		c.startWatch()
	}
	go func() {
		<-c.ready
		s.prewarmMdcItemIndex()
		s.backfillStrmURLs()
	}()
}

// WaitCatalogReady blocks until the initial bootstrap scan has finished.
func (s *Server) WaitCatalogReady(timeout time.Duration) bool {
	c := s.ensureCatalog()
	if c == nil {
		return false
	}
	if timeout <= 0 {
		<-c.ready
		return true
	}
	select {
	case <-c.ready:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (c *Catalog) bootstrap() {
	start := time.Now()
	defer func() {
		atomic.StoreInt32(&c.usable, 1)
		c.once.Do(func() { close(c.ready) })
		log.Printf("[catalog] usable, bootstrap took %s", time.Since(start).Round(time.Millisecond))
	}()
	tSync := time.Now()
	if err := c.syncLibraries(); err != nil {
		log.Printf("[catalog] sync libraries: %v", err)
	}
	syncDur := time.Since(tSync)
	done := c.meta("bootstrap_done") == "1"
	tScan := time.Now()
	if !c.s.cfgSnap().CatalogSkipScan && (!done || c.s.cfgSnap().CatalogScanOnStart) {
		for _, l := range c.s.getLibraries() {
			c.scanLibrary(l, false)
		}
	} else {
		log.Printf("[catalog] startup scan skipped (skip_scan=%v done=%v scan_on_start=%v)", c.s.cfgSnap().CatalogSkipScan, done, c.s.cfgSnap().CatalogScanOnStart)
	}
	scanDur := time.Since(tScan)
	tStats := time.Now()
	c.recomputeStats()
	statsDur := time.Since(tStats)
	// FTS version changes are rare (schema/tokenizer upgrades) and search must
	// work immediately after ready, so only that case blocks bootstrap. The
	// routine count check and stale-row cleanup run after ready instead of
	// making every startup wait on cold 600MB DB scans.
	ftsVersionChanged := c.meta("fts_version") != catalogFtsVersion
	if ftsVersionChanged {
		tFTS := time.Now()
		c.ftsEnsure()
		log.Printf("[catalog] fts upgrade took %s", time.Since(tFTS).Round(time.Millisecond))
	}
	log.Printf("[catalog] bootstrap steps: sync=%s scan=%s stats=%s",
		syncDur.Round(time.Millisecond), scanDur.Round(time.Millisecond), statsDur.Round(time.Millisecond))
	if !done {
		c.setMeta("bootstrap_done", "1")
		c.setMeta("bootstrap_at", strconv.FormatInt(time.Now().Unix(), 10))
	}
	c.statusMu.Lock()
	c.lastScanAt = time.Now().Unix()
	c.statusMu.Unlock()
	go func() {
		<-c.ready
		// Give the first request(s) after startup a clean window: cleanup and
		// the FTS count scan are cold-IO heavy and were delaying the initial
		// playlist request by several seconds right after a restart.
		time.Sleep(3 * time.Second)
		c.maintenance()
	}()
}

func (c *Catalog) maintenance() {
	t := time.Now()
	c.cleanupDeletedMedia()
	cleanDur := time.Since(t)
	t = time.Now()
	c.ftsEnsure()
	ftsDur := time.Since(t)
	log.Printf("[catalog] maintenance: cleanup=%s fts=%s", cleanDur.Round(time.Millisecond), ftsDur.Round(time.Millisecond))
}

func (c *Catalog) usableNow() bool {
	return c != nil && c.enabled && c.db != nil && atomic.LoadInt32(&c.usable) == 1
}

func (c *Catalog) meta(k string) string {
	if c == nil || c.db == nil {
		return ""
	}
	var v string
	_ = c.db.QueryRow("select v from meta where k=?", k).Scan(&v)
	return v
}

func (c *Catalog) setMeta(k, v string) {
	if c == nil || c.db == nil {
		return
	}
	c.wq.Lock()
	defer c.wq.Unlock()
	_, _ = c.db.Exec("insert into meta(k,v) values(?,?) on conflict(k) do update set v=excluded.v", k, v)
}

func (c *Catalog) queryMaps(q string, args ...any) []map[string]any {
	if c == nil {
		return nil
	}
	return queryMapsDB(c.db, q, args...)
}

package server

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
)

// ---------------- Catalog: local media index ----------------
//
// The catalog is a disposable SQLite index over the configured library roots.
// The filesystem is always the source of truth: scans upsert items and
// soft-delete rows that disappeared, and the fsnotify watcher applies the same
// per-folder logic to live changes.

const catalogSchemaBase = `
CREATE TABLE IF NOT EXISTS library(
  id INTEGER PRIMARY KEY,
  name TEXT UNIQUE NOT NULL,
  source TEXT,
  root_path TEXT,
  host_root TEXT,
  enabled INTEGER DEFAULT 1,
  created_at INTEGER
);
CREATE TABLE IF NOT EXISTS item(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  public_id TEXT UNIQUE NOT NULL,
  library_id INTEGER NOT NULL,
  rel_dir TEXT NOT NULL,
  title TEXT,
  sort_title TEXT,
  num TEXT,
  year INTEGER DEFAULT 0,
  premiere_date INTEGER DEFAULT 0,
  studio TEXT,
  runtime TEXT,
  overview TEXT,
  tags TEXT,
  genres TEXT,
  actors TEXT,
  original TEXT,
  series TEXT,
  series_key TEXT DEFAULT '',
  season_no INTEGER DEFAULT 0,
  episode_no INTEGER DEFAULT 0,
  label TEXT,
  publisher TEXT,
  date_created INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  nfo_mtime INTEGER DEFAULT 0,
  has_poster INTEGER DEFAULT 0,
  has_overview INTEGER DEFAULT 0,
  poster_ver INTEGER DEFAULT 1,
  deleted_at INTEGER DEFAULT 0,
  UNIQUE(library_id, rel_dir)
);
CREATE INDEX IF NOT EXISTS idx_cat_item_lib_date ON item(library_id, date_created DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_cat_item_num ON item(num);
CREATE INDEX IF NOT EXISTS idx_cat_item_sort ON item(library_id, sort_title);
CREATE INDEX IF NOT EXISTS idx_cat_item_lib_sort ON item(library_id, deleted_at, sort_title, id);
CREATE INDEX IF NOT EXISTS idx_cat_item_del_sort ON item(deleted_at, sort_title, id);
CREATE INDEX IF NOT EXISTS idx_cat_item_flags ON item(deleted_at, library_id, has_poster, has_overview);
CREATE INDEX IF NOT EXISTS idx_cat_item_pub ON item(public_id);
CREATE TABLE IF NOT EXISTS media_file(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER NOT NULL,
  rel_path TEXT NOT NULL,
  host_path TEXT,
  kind TEXT,
  size INTEGER DEFAULT 0,
  mtime INTEGER DEFAULT 0,
  width INTEGER DEFAULT 0,
  height INTEGER DEFAULT 0,
  container TEXT,
  version_label TEXT,
  season_no INTEGER DEFAULT 0,
  episode_no INTEGER DEFAULT 0,
  is_primary INTEGER DEFAULT 0,
  has_sub INTEGER DEFAULT 0,
  strm_url TEXT DEFAULT '',
  UNIQUE(item_id, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_cat_file_item ON media_file(item_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cat_file_path ON media_file(host_path);
CREATE TABLE IF NOT EXISTS subtitle(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  media_file_id INTEGER NOT NULL,
  rel_path TEXT NOT NULL,
  lang TEXT,
  label TEXT,
  format TEXT,
  mtime INTEGER DEFAULT 0,
  UNIQUE(media_file_id, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_cat_sub_file ON subtitle(media_file_id);
CREATE TABLE IF NOT EXISTS artwork(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER NOT NULL,
  kind TEXT NOT NULL,
  rel_path TEXT,
  mtime INTEGER DEFAULT 0,
  UNIQUE(item_id, kind, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_cat_art_item ON artwork(item_id);
CREATE TABLE IF NOT EXISTS play_progress(
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  position_ms INTEGER DEFAULT 0,
  duration_ms INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_cat_progress_time ON play_progress(user_key, updated_at DESC);
CREATE TABLE IF NOT EXISTS play_history(
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  position_ms INTEGER DEFAULT 0,
  last_event TEXT DEFAULT 'progress',
  play_count INTEGER DEFAULT 1,
  last_played_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_cat_history_time ON play_history(user_key, last_played_at DESC);
CREATE TABLE IF NOT EXISTS lib_stat(
  library_id INTEGER PRIMARY KEY,
  total INTEGER DEFAULT 0,
  no_poster INTEGER DEFAULT 0,
  no_overview INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS scan_dir(
  library_id INTEGER NOT NULL,
  rel_dir TEXT NOT NULL,
  dir_mtime INTEGER DEFAULT 0,
  last_scan_at INTEGER DEFAULT 0,
  PRIMARY KEY(library_id, rel_dir)
);
CREATE TABLE IF NOT EXISTS notification(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER,
  public_id TEXT,
  title TEXT,
  lib TEXT,
  num TEXT,
  poster TEXT,
  created_at INTEGER DEFAULT 0,
  read INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS notify_log(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER,
  public_id TEXT,
  event TEXT,
  title TEXT,
  ok INTEGER DEFAULT 0,
  error TEXT,
  created_at INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS item_user(
  item_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  favorite INTEGER DEFAULT 0,
  played INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, user_key)
);
CREATE TABLE IF NOT EXISTS media_user(
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  favorite INTEGER DEFAULT 0,
  played INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_cat_media_user_file ON media_user(media_file_id, user_key);
CREATE TABLE IF NOT EXISTS media_probe(
  media_file_id INTEGER PRIMARY KEY,
  width INTEGER DEFAULT 0,
  height INTEGER DEFAULT 0,
  duration_ms INTEGER DEFAULT 0,
  bitrate INTEGER DEFAULT 0,
  video_codec TEXT DEFAULT '',
  audio_codec TEXT DEFAULT '',
  codec_tag TEXT DEFAULT '',
  container TEXT DEFAULT '',
  probed_mtime INTEGER DEFAULT 0,
  probed_at INTEGER DEFAULT 0,
  error TEXT DEFAULT ''
);
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT);
`

const catalogSchemaFTS = `CREATE VIRTUAL TABLE IF NOT EXISTS item_fts USING fts5(title, num, tokenize='trigram');`

const catalogFtsVersion = "2"

// Catalog holds the SQLite index, scan state and watcher state.
type Catalog struct {
	s       *Server
	db      *sql.DB
	enabled bool
	started time.Time
	ready   chan struct{}
	once    sync.Once

	writeMu sync.Mutex // serializes catalog writes
	scanMu  sync.Mutex // serializes library/folder scans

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

	itemsCacheMu sync.Mutex
	itemsCache   map[string]catalogItemsCacheEntry
	itemsGen     uint64

	watchMu      sync.Mutex
	watchEnabled bool
	watcher      *catalogWatcher
	watchStarted time.Time
	watchEvents  int64
	watchLastAt  time.Time
	watchLastErr string
	watchRoots   []string
	watchFailed  map[string]string
	watchFailMu  sync.Mutex
	watchAddMu   sync.Mutex
}

type catalogItemsCacheEntry struct {
	at  time.Time
	val map[string]any
}

func catalogHashID(libName, relDir string) string {
	sum := sha1.Sum([]byte("cat|" + libName + "|" + relDir))
	return hex.EncodeToString(sum[:])
}

// ensureCatalog opens the catalog database once. It returns nil when catalog
// support is disabled in configuration.
func (s *Server) ensureCatalog() *Catalog {
	s.catOnce.Do(func() {
		c := &Catalog{
			s:            s,
			enabled:      s.cfg.CatalogEnabled,
			started:      time.Now(),
			ready:        make(chan struct{}),
			libIDs:       map[string]int64{},
			itemsCache:   map[string]catalogItemsCacheEntry{},
			watchEnabled: s.cfg.CatalogWatch,
			watchFailed:  map[string]string{},
		}
		s.cat = c
		if !c.enabled {
			close(c.ready)
			return
		}
		path := s.cfg.CatalogDB
		if strings.TrimSpace(path) == "" {
			path = filepath.Join(s.cfg.DataDir, "mma_catalog.db")
		}
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
		if err != nil {
			c.lastScanErr = err.Error()
			log.Printf("[catalog] open failed: %v", err)
			close(c.ready)
			return
		}
		db.SetMaxOpenConns(4)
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
		if err := s.migrateDefaultUserData(db); err != nil {
			log.Printf("[rbac] default user migration failed: %v", err)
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
	if c.watchEnabled {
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
	if !c.s.cfg.CatalogSkipScan && (!done || c.s.cfg.CatalogScanOnStart) {
		for _, l := range c.s.getLibraries() {
			c.scanLibrary(l, false)
		}
	} else {
		log.Printf("[catalog] startup scan skipped (skip_scan=%v done=%v scan_on_start=%v)", c.s.cfg.CatalogSkipScan, done, c.s.cfg.CatalogScanOnStart)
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
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, _ = c.db.Exec("insert into meta(k,v) values(?,?) on conflict(k) do update set v=excluded.v", k, v)
}

func (c *Catalog) queryMaps(q string, args ...any) []map[string]any {
	if c == nil || c.db == nil {
		return nil
	}
	rows, err := c.db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) != nil {
			continue
		}
		m := make(map[string]any, len(cols))
		for i, col := range cols {
			if b, ok := vals[i].([]byte); ok {
				m[col] = string(b)
			} else {
				m[col] = vals[i]
			}
		}
		out = append(out, m)
	}
	return out
}

func (c *Catalog) syncLibraries() error {
	if c == nil || c.db == nil {
		return nil
	}
	libs := c.s.getLibraries()
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.libIDMu.Lock()
	c.libIDs = map[string]int64{}
	c.libIDMu.Unlock()
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keep := map[string]bool{}
	now := time.Now().Unix()
	for _, l := range libs {
		keep[l.Name] = true
		root := c.s.resolveHostPath(l.Path)
		if _, err := tx.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at,public_id)
			values(?,?,?,?,1,?,?)
			on conflict(name) do update set source=excluded.source,root_path=excluded.root_path,host_root=excluded.host_root,enabled=1`,
			l.Name, l.Source, l.Path, root, now, newOpaqueID()); err != nil {
			return err
		}
	}
	rows, err := tx.Query("select id, name, coalesce(enabled,1) from library")
	if err != nil {
		return err
	}
	type libRow struct {
		id      int64
		name    string
		enabled int
	}
	var existing []libRow
	for rows.Next() {
		var r libRow
		if rows.Scan(&r.id, &r.name, &r.enabled) == nil {
			existing = append(existing, r)
		}
	}
	rows.Close()
	removed := 0
	for _, lr := range existing {
		if keep[lr.name] {
			continue
		}
		// A disabled/removed library must release media_file.host_path rows,
		// otherwise a new library pointing at an overlapping path can never
		// index those files (host_path is globally unique).
		// Skip rows already soft-deleted and stripped by an earlier startup.
		// Re-processing all 160 historical rows on every boot only burns a
		// write transaction and spams the "cleaned" log.
		itemRows, e := tx.Query(`select id, deleted_at from item where library_id=? and (
			deleted_at=0
			or exists(select 1 from media_file mf where mf.item_id=item.id)
			or exists(select 1 from artwork a where a.item_id=item.id)
		)`, lr.id)
		if e != nil {
			return e
		}
		type itemRow struct {
			id        int64
			deletedAt int64
		}
		var items []itemRow
		for itemRows.Next() {
			var it itemRow
			if itemRows.Scan(&it.id, &it.deletedAt) == nil {
				items = append(items, it)
			}
		}
		itemRows.Close()
		for _, it := range items {
			c.deleteItemMediaFilesTx(tx, it.id)
			if _, e := tx.Exec("delete from artwork where item_id=?", it.id); e != nil {
				return e
			}
			if it.deletedAt == 0 {
				if _, e := tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, it.id); e != nil {
					return e
				}
				removed++
			}
			if _, e := tx.Exec("delete from item_fts where rowid=?", it.id); e != nil {
				return e
			}
		}
		if _, e := tx.Exec("delete from scan_dir where library_id=?", lr.id); e != nil {
			return e
		}
		if _, e := tx.Exec("update library set enabled=0 where id=?", lr.id); e != nil {
			return e
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.mdcLibMu.Lock()
	c.mdcLibCache = nil
	c.mdcLibMu.Unlock()
	if removed > 0 {
		c.invalidateItemsCache()
		log.Printf("[catalog] cleaned %d items from disabled libraries", removed)
	}
	return nil
}

func (c *Catalog) libraryID(name string) int64 {
	if c == nil || c.db == nil {
		return 0
	}
	c.libIDMu.Lock()
	if id, ok := c.libIDs[name]; ok {
		c.libIDMu.Unlock()
		return id
	}
	c.libIDMu.Unlock()
	var id int64
	_ = c.db.QueryRow("select id from library where name=?", name).Scan(&id)
	if id != 0 {
		c.libIDMu.Lock()
		c.libIDs[name] = id
		c.libIDMu.Unlock()
	}
	return id
}

func (c *Catalog) syncLibraryRow(l Library) int64 {
	id := c.libraryID(l.Name)
	if id == 0 {
		_ = c.syncLibraries()
		id = c.libraryID(l.Name)
	}
	return id
}

func (c *Catalog) recomputeStats() {
	if c == nil || c.db == nil {
		return
	}
	c.invalidateItemsCache()
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	now := time.Now().Unix()
	_, _ = c.db.Exec("delete from lib_stat")
	_, _ = c.db.Exec(`insert into lib_stat(library_id,total,no_poster,no_overview,updated_at)
		select library_id, count(*),
			sum(case when has_poster=0 then 1 else 0 end),
			sum(case when has_overview=0 then 1 else 0 end), ?
		from item where deleted_at=0 group by library_id`, now)
}

func (c *Catalog) updateLibStat(libID int64) {
	if c == nil || c.db == nil || libID == 0 {
		return
	}
	c.writeMu.Lock()
	if _, err := c.db.Exec(`insert into lib_stat(library_id,total,no_poster,no_overview,updated_at)
		select ?, count(*), sum(case when has_poster=0 then 1 else 0 end),
			sum(case when has_overview=0 then 1 else 0 end), ?
		from item where deleted_at=0 and library_id=?
		on conflict(library_id) do update set total=excluded.total,no_poster=excluded.no_poster,no_overview=excluded.no_overview,updated_at=excluded.updated_at`,
		libID, time.Now().Unix(), libID); err != nil {
		log.Printf("[catalog] updateLibStat %d: %v", libID, err)
	}
	c.writeMu.Unlock()
	// Clear again after the stat row lands: a concurrent list request between
	// the item upsert and this update may have cached the old total.
	c.invalidateItemsCache()
}

func (c *Catalog) ftsEnsure() {
	if c == nil || c.db == nil {
		return
	}
	need := c.meta("fts_version") != catalogFtsVersion
	if !need {
		var active, fts int64
		_ = c.db.QueryRow("select count(*) from item where deleted_at=0").Scan(&active)
		_ = c.db.QueryRow("select count(*) from item_fts").Scan(&fts)
		need = active != fts
	}
	if !need {
		return
	}
	c.ftsRebuildAll()
	c.setMeta("fts_version", catalogFtsVersion)
}

func (c *Catalog) ftsRebuildAll() {
	if c == nil || c.db == nil {
		return
	}
	c.writeMu.Lock()
	tx, err := c.db.Begin()
	if err == nil {
		_, _ = tx.Exec("delete from item_fts")
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) select id,coalesce(title,''),coalesce(num,'') from item where deleted_at=0")
		if e := tx.Commit(); e != nil {
			err = e
		}
	}
	c.writeMu.Unlock()
	if err != nil {
		log.Printf("[catalog] fts rebuild failed: %v", err)
	}
}

func (c *Catalog) ftsRebuildLibrary(libID int64) {
	if c == nil || c.db == nil || libID == 0 {
		return
	}
	c.writeMu.Lock()
	tx, err := c.db.Begin()
	if err == nil {
		_, _ = tx.Exec("delete from item_fts where rowid in (select id from item where library_id=?)", libID)
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) select id,coalesce(title,''),coalesce(num,'') from item where deleted_at=0 and library_id=?", libID)
		if e := tx.Commit(); e != nil {
			err = e
		}
	}
	c.writeMu.Unlock()
	if err != nil {
		log.Printf("[catalog] fts rebuild lib %d failed: %v", libID, err)
	}
}

func (c *Catalog) cleanupDeletedMedia() {
	if c == nil || c.db == nil {
		return
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	tx, err := c.db.Begin()
	if err != nil {
		return
	}
	del := func(q string, args ...any) int64 {
		r, e := tx.Exec(q, args...)
		if e != nil {
			return 0
		}
		n, _ := r.RowsAffected()
		return n
	}
	var n int64
	var hasDeletedMedia int
	_ = tx.QueryRow(`select exists(select 1 from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0) limit 1`).Scan(&hasDeletedMedia)
	if hasDeletedMedia == 1 {
		n += del(`delete from subtitle where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
		n += del(`delete from media_user where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
		n += del(`delete from play_progress where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
		n += del(`delete from play_history where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
		n += del(`delete from media_file where item_id in (select id from item where deleted_at>0)`)
	}
	var hasDeletedArtwork int
	_ = tx.QueryRow(`select exists(select 1 from item i join artwork a on a.item_id=i.id where i.deleted_at>0 limit 1)`).Scan(&hasDeletedArtwork)
	if hasDeletedArtwork == 1 {
		n += del(`delete from artwork where item_id in (select id from item where deleted_at>0)`)
	}
	orphan := func(table string) bool {
		var x int
		_ = tx.QueryRow("select exists(select 1 from " + table + " t where not exists(select 1 from media_file mf where mf.id=t.media_file_id)) limit 1").Scan(&x)
		return x == 1
	}
	if orphan("subtitle") {
		n += del(`delete from subtitle where not exists(select 1 from media_file mf where mf.id=subtitle.media_file_id)`)
	}
	if orphan("media_user") {
		n += del(`delete from media_user where not exists(select 1 from media_file mf where mf.id=media_user.media_file_id)`)
	}
	if orphan("play_progress") {
		n += del(`delete from play_progress where not exists(select 1 from media_file mf where mf.id=play_progress.media_file_id)`)
	}
	if orphan("play_history") {
		n += del(`delete from play_history where not exists(select 1 from media_file mf where mf.id=play_history.media_file_id)`)
	}
	if e := tx.Commit(); e != nil {
		log.Printf("[catalog] cleanup commit: %v", e)
		return
	}
	if n > 0 {
		log.Printf("[catalog] cleanup removed %d stale media/artwork rows", n)
	}
}

func (c *Catalog) invalidateItemsCache() {
	if c == nil {
		return
	}
	c.itemsCacheMu.Lock()
	c.itemsCache = map[string]catalogItemsCacheEntry{}
	c.itemsGen++
	c.itemsCacheMu.Unlock()
}

func (c *Catalog) status() map[string]any {
	if c == nil || !c.enabled || c.db == nil {
		return map[string]any{"enabled": false}
	}
	var items, files, subs, notifs int64
	_ = c.db.QueryRow("select count(*) from item where deleted_at=0").Scan(&items)
	_ = c.db.QueryRow("select count(*) from media_file").Scan(&files)
	_ = c.db.QueryRow("select count(*) from subtitle").Scan(&subs)
	_ = c.db.QueryRow("select count(*) from notification where read=0").Scan(&notifs)
	c.statusMu.Lock()
	scanning := c.scanning
	scanLib := c.scanLib
	lastErr := c.lastScanErr
	lastScan := c.lastScanAt
	scannedDirs := c.scannedDirs
	scannedItems := c.scannedItems
	c.statusMu.Unlock()
	lastScanText := ""
	if lastScan > 0 {
		lastScanText = time.Unix(lastScan, 0).Format(time.RFC3339)
	}
	started := ""
	if !c.started.IsZero() {
		started = c.started.Format(time.RFC3339)
	}
	out := map[string]any{
		"enabled": true, "usable": atomic.LoadInt32(&c.usable) == 1,
		"items": items, "files": files, "subtitles": subs, "unread": notifs,
		"bootstrap_done": c.meta("bootstrap_done") == "1", "last_scan": lastScanText,
		"db": c.s.cfg.CatalogDB, "started_at": started,
		"scanning": scanning, "current_lib": scanLib,
		"scanned_dirs": scannedDirs, "scanned_items": scannedItems,
	}
	if lastErr != "" {
		out["last_error"] = lastErr
	}
	return out
}

// rescan enqueues a background rescan. full ignores scan_dir mtimes; lib limits
// it to one library; item rescans a single public id.
func (c *Catalog) rescan(full bool, libName, itemID string) bool {
	if c == nil || !c.enabled || c.db == nil {
		return false
	}
	if itemID != "" {
		go func() { c.rescanItem(itemID) }()
		return true
	}
	var names []string
	if libName != "" {
		names = []string{libName}
	}
	return c.rescanLibs(full, names)
}

// rescanLibs enqueues a background rescan of only the named libraries (all
// when libNames is empty). Adding a library must not rescan every library.
func (c *Catalog) rescanLibs(full bool, libNames []string) bool {
	if c == nil || !c.enabled || c.db == nil {
		return false
	}
	names := append([]string{}, libNames...)
	go func() {
		_ = c.syncLibraries()
		libs := c.s.getLibraries()
		want := map[string]bool{}
		for _, n := range names {
			want[n] = true
		}
		scanned := 0
		for _, l := range libs {
			if len(want) > 0 && !want[l.Name] {
				continue
			}
			c.scanLibrary(l, full)
			scanned++
		}
		c.recomputeStats()
		c.ftsEnsure()
		log.Printf("[catalog] rescan done (%d libraries)", scanned)
	}()
	return true
}

func (c *Catalog) rescanItem(publicID string) bool {
	rows := c.queryMaps(`select i.rel_dir, l.name as lib, l.host_root from item i join library l on l.id=i.library_id where i.public_id=? limit 1`, publicID)
	if len(rows) == 0 {
		return false
	}
	libName := mapStr(rows[0], "lib")
	root := mapStr(rows[0], "host_root")
	rel := mapStr(rows[0], "rel_dir")
	lib, ok := c.s.catalogLibraryByName(libName)
	if !ok {
		return false
	}
	folder := root
	if rel != "" && rel != "." {
		folder = filepath.Join(root, rel)
	}
	c.scanFolder(lib, folder, true)
	c.updateLibStat(c.libraryID(lib.Name))
	return true
}

func (c *Catalog) catalogLibraryByName(name string) (Library, bool) {
	for _, l := range c.s.getLibraries() {
		if l.Name == name {
			return l, true
		}
	}
	return Library{}, false
}

func (s *Server) catalogLibraryByName(name string) (Library, bool) {
	for _, l := range s.getLibraries() {
		if l.Name == name {
			return l, true
		}
	}
	return Library{}, false
}

func (c *Catalog) catalogItemMap(r map[string]any) map[string]any {
	id := mapStr(r, "public_id")
	hostPath := mapStr(r, "host_path")
	folder := filepath.Dir(hostPath)
	if hostPath == "" {
		folder = ""
	}
	premiere := ""
	if v, ok := mapInt64(r, "premiere_date"); ok && v > 0 {
		premiere = time.Unix(v, 0).Format("2006-01-02")
	}
	year, _ := mapInt64(r, "year")
	hasPoster := mapInt64Must(r, "has_poster") > 0
	hasOverview := mapInt64Must(r, "has_overview") > 0
	out := map[string]any{
		"id": id, "name": mapStr(r, "title"), "path": hostPath, "folder": folder,
		"lib": mapStr(r, "lib"), "num": mapStr(r, "num"),
		"year": year, "premiere": premiere,
		"has_poster": hasPoster, "has_overview": hasOverview,
		"has_nfo":         mapInt64Must(r, "nfo_mtime") > 0 || hasOverview,
		"has_poster_file": hasPoster,
		"poster":          "/api/emby/poster?id=" + id + "&v=" + strconv.FormatInt(mapInt64Must(r, "poster_ver"), 10),
		"local":           true,
		"series_key":      mapStr(r, "series_key"),
		"season_no":       mapInt64Must(r, "season_no"),
	}
	eligible, info, linked := c.s.mdcItemState(map[string]any{
		"lib": mapStr(r, "lib"), "rel_dir": mapStr(r, "rel_dir"),
		"num": mapStr(r, "num"), "title": mapStr(r, "title"),
	})
	applyMdcState(out, eligible, info, linked)
	return out
}

func mapInt64Must(m map[string]any, k string) int64 {
	v, _ := mapInt64(m, k)
	return v
}

func (c *Catalog) items(lib, filter, term string, page, size int, allowed map[string]bool) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 24
	}
	if size > 60 {
		size = 60
	}
	allowedKey := "*"
	if allowed != nil {
		names := make([]string, 0, len(allowed))
		for n := range allowed {
			names = append(names, n)
		}
		sort.Strings(names)
		allowedKey = strings.Join(names, ",")
	}
	key := fmt.Sprintf("%s|%s|%s|%d|%d|%s", lib, filter, term, page, size, allowedKey)
	c.itemsCacheMu.Lock()
	if hit, ok := c.itemsCache[key]; ok && time.Since(hit.at) < 30*time.Second {
		c.itemsCacheMu.Unlock()
		return hit.val
	}
	itemsGenSnapshot := c.itemsGen
	c.itemsCacheMu.Unlock()
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	ftsFrom := "item i join library l on l.id=i.library_id"
	if lib != "" {
		where = append(where, "l.name=?")
		args = append(args, lib)
	}
	where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
	switch filter {
	case "any":
		where = append(where, "(i.has_poster=0 or i.has_overview=0)")
	case "overview":
		where = append(where, "i.has_overview=0")
	case "poster":
		where = append(where, "i.has_poster=0")
	}
	if term != "" {
		if len([]rune(term)) >= 3 {
			q := `"` + strings.ReplaceAll(term, `"`, "") + `"`
			// CROSS JOIN forces FTS5 to drive the query. Without it SQLite
			// scans every item and probes item_fts per row, which turns a
			// no-library search into tens of seconds on a 170k-item catalog.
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
	_ = c.db.QueryRow("select count(*) from "+ftsFrom+" where "+wq, args...).Scan(&total)
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := c.queryMaps(`select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from `+ftsFrom+` where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	// One aggregate query for the whole page instead of two queries per row.
	counts := map[int64][2]int{}
	if len(rows) > 0 {
		ids := make([]any, 0, len(rows))
		ph := make([]string, 0, len(rows))
		for _, r := range rows {
			id, _ := mapInt64(r, "id")
			ids = append(ids, id)
			ph = append(ph, "?")
		}
		for _, cr := range c.queryMaps("select item_id, count(*) as mc, coalesce(sum(case when episode_no>0 then 1 else 0 end),0) as ec from media_file where item_id in ("+strings.Join(ph, ",")+") group by item_id", ids...) {
			counts[mapInt64Must(cr, "item_id")] = [2]int{int(mapInt64Must(cr, "mc")), int(mapInt64Must(cr, "ec"))}
		}
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		it := c.catalogItemMap(r)
		id, _ := mapInt64(r, "id")
		cc := counts[id]
		mc, ec := cc[0], cc[1]
		it["media_count"] = mc
		it["episode_count"] = ec
		it["is_series"] = mc > 0 && ec > 0
		items = append(items, it)
	}
	out := map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": ""}
	c.itemsCacheMu.Lock()
	if c.itemsGen == itemsGenSnapshot {
		if len(c.itemsCache) > 80 {
			c.itemsCache = map[string]catalogItemsCacheEntry{}
		}
		c.itemsCache[key] = catalogItemsCacheEntry{at: time.Now(), val: out}
	}
	c.itemsCacheMu.Unlock()
	return out
}

func (c *Catalog) overview() map[string]any {
	rows := c.queryMaps(`select l.name, coalesce(s.total,0) as total, coalesce(s.no_poster,0) as np, coalesce(s.no_overview,0) as no
		from library l left join lib_stat s on s.library_id=l.id where l.enabled=1 order by l.id`)
	libsOut := []map[string]any{}
	var total, np, no int64
	for _, r := range rows {
		n := mapInt64Must(r, "total")
		libsOut = append(libsOut, map[string]any{
			"name": mapStr(r, "name"), "total": n,
			"no_poster": mapInt64Must(r, "np"), "no_overview": mapInt64Must(r, "no"),
		})
		total += n
		np += mapInt64Must(r, "np")
		no += mapInt64Must(r, "no")
	}
	return map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libsOut, "ts": float64(time.Now().Unix())}
}

// ---- HTTP handlers ----

func (s *Server) handleCatalogStatus(w http.ResponseWriter, r *http.Request) {
	c := s.ensureCatalog()
	writeJSON(w, 200, c.status())
}

func (s *Server) handleCatalogRescan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		writeJSON(w, 400, map[string]any{"error": "catalog disabled"})
		return
	}
	q := r.URL.Query()
	full := q.Get("full") == "1"
	libName := strings.TrimSpace(q.Get("lib"))
	itemID := strings.TrimSpace(q.Get("item"))
	if itemID != "" {
		ok := c.rescanItem(itemID)
		writeJSON(w, 200, map[string]any{"ok": ok, "item": itemID})
		return
	}
	c.rescan(full, libName, "")
	writeJSON(w, 200, map[string]any{"ok": true, "full": full, "lib": libName})
}

func (s *Server) handleCatalogItems(w http.ResponseWriter, r *http.Request) {
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		writeJSON(w, 503, map[string]any{"error": "catalog not ready"})
		return
	}
	q := r.URL.Query()
	lib := strings.TrimSpace(q.Get("lib"))
	filter := q.Get("filter")
	if filter == "" {
		filter = "all"
	}
	term := strings.TrimSpace(q.Get("q"))
	page := parseLimit(q.Get("page"), 1)
	if page < 1 {
		page = 1
	}
	size := parseLimit(q.Get("size"), 24)
	writeJSON(w, 200, c.items(lib, filter, term, page, size, s.allowedLibraries(r)))
}

// handleCatalogWatch toggles the fsnotify watcher and persists catalog.watch.
func (s *Server) handleCatalogWatch(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.handleCatalogWatchStatus(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	enabled, ok := req["enabled"].(bool)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "missing enabled"})
		return
	}
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		writeJSON(w, 400, map[string]any{"error": "catalog disabled"})
		return
	}
	if err := s.setCatalogWatchSetting(enabled); err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	c.setWatchEnabled(enabled)
	writeJSON(w, 200, s.catalogWatchStatus())
}

func (s *Server) setCatalogWatchSetting(enabled bool) error {
	return s.cfgStore.update(func(d map[string]any) error {
		cat := asMap(d["catalog"])
		if cat == nil {
			cat = map[string]any{}
		}
		cat["watch"] = enabled
		d["catalog"] = cat
		return nil
	})
}

// catalogEpisodeInfo recognizes S01E02 / E02 / 第2集 in file names.
func catalogEpisodeInfo(p string) (season, episode int, ok bool) {
	base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	if m := catEpisodeRe.FindStringSubmatch(base); len(m) > 2 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, e > 0
	}
	if m := catEpisodeCnRe.FindStringSubmatch(base); len(m) > 1 {
		e, _ := strconv.Atoi(m[1])
		return 1, e, e > 0
	}
	if m := catEpisodeOnly.FindStringSubmatch(base); len(m) > 1 {
		e, _ := strconv.Atoi(m[1])
		return 1, e, e > 0
	}
	return 0, 0, false
}

// jsonStringArray is a small helper for NFO tag/genre/actor arrays.
func jsonStringArray(v any) string {
	arr, _ := v.([]string)
	if arr == nil {
		arr = []string{}
	}
	b, _ := json.Marshal(arr)
	return string(b)
}

func nfoStrings(m map[string]any, key string) []string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return []string{}
	}
	switch t := raw.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return []string{}
		}
		return []string{t}
	}
	return []string{}
}

func sortedStrings(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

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
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// ---------------- 媒体索引库（Catalog） ----------------
// 目标：首次全量建索引，之后只做增量更新；前台请求只查索引，不再扫目录 / 查 Emby 大库。

var (
	catalogOn        = false
	catalogUsable    int32
	catalogDB        *sql.DB
	catalogWriteMu   sync.Mutex
	catalogBootAt    = time.Now()
	catalogLastLog   time.Time
	catalogBulkDirty int32
)

const catalogSchema = `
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
  is_primary INTEGER DEFAULT 0,
  has_sub INTEGER DEFAULT 0,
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
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT);
CREATE VIRTUAL TABLE IF NOT EXISTS item_fts USING fts5(title, num, tokenize='trigram');
`

func initCatalog() error {
	catalogOn = catalogEnabledSetting()
	if !catalogOn {
		return nil
	}
	path := CatalogDBPath
	if path == "" {
		path = envOr("MMA_CATALOG_DB", filepath.Join(DataDir, "mma_catalog.db"))
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		catalogOn = false
		return err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(catalogSchema); err != nil {
		db.Close()
		catalogOn = false
		return err
	}
	catalogDB = db
	if err := catalogSyncLibraries(); err != nil {
		catalogOn = false
		return err
	}
	log.Printf("[catalog] ready: %s", path)
	return nil
}

func catalogMeta(k string) string {
	if catalogDB == nil {
		return ""
	}
	var v string
	_ = catalogDB.QueryRow("select v from meta where k=?", k).Scan(&v)
	return v
}

func catalogSetMeta(k, v string) {
	if catalogDB == nil {
		return
	}
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	_, _ = catalogDB.Exec("insert into meta(k,v) values(?,?) on conflict(k) do update set v=excluded.v", k, v)
}

func catalogSyncLibraries() error {
	if catalogDB == nil {
		return nil
	}
	libs := getLibraries()
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	catalogLibIDMu.Lock()
	catalogLibIDCache = map[string]int64{}
	catalogLibIDMu.Unlock()
	tx, err := catalogDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keep := map[string]bool{}
	now := time.Now().Unix()
	for _, l := range libs {
		keep[l.Name] = true
		root := libraryHostRoot(l)
		if _, err := tx.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at)
			values(?,?,?,?,1,?)
			on conflict(name) do update set source=excluded.source,root_path=excluded.root_path,host_root=excluded.host_root,enabled=1`,
			l.Name, l.Source, l.Path, root, now); err != nil {
			return err
		}
	}
	rows, err := tx.Query("select name from library where enabled=1")
	if err != nil {
		return err
	}
	names := []string{}
	for rows.Next() {
		var nm string
		if rows.Scan(&nm) == nil {
			names = append(names, nm)
		}
	}
	rows.Close()
	for _, nm := range names {
		if !keep[nm] {
			if _, err := tx.Exec("update library set enabled=0 where name=?", nm); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

var (
	catalogLibIDMu    sync.Mutex
	catalogLibIDCache = map[string]int64{}
)

func catalogLibraryID(name string) int64 {
	catalogLibIDMu.Lock()
	if id, ok := catalogLibIDCache[name]; ok {
		catalogLibIDMu.Unlock()
		return id
	}
	catalogLibIDMu.Unlock()
	var id int64
	_ = catalogDB.QueryRow("select id from library where name=?", name).Scan(&id)
	if id != 0 {
		catalogLibIDMu.Lock()
		catalogLibIDCache[name] = id
		catalogLibIDMu.Unlock()
	}
	return id
}

func catalogLibByHostFolder(folder string) *Library {
	l := libForHostFolder(folder)
	if l == nil {
		return nil
	}
	return l
}

func catalogSyncLibraryRow(l Library) int64 {
	id := catalogLibraryID(l.Name)
	if id == 0 {
		_ = catalogSyncLibraries()
		id = catalogLibraryID(l.Name)
	}
	return id
}

// 扫描任务队列：避免后台连续添加多个媒体库时同时启动多个全量扫描，
// 在 catalogWriteMu 上互相抢占，导致 /api/libs 的同步等待被拖到几十秒。
type catalogScanJob struct {
	lib   Library
	force bool
	emit  bool
}

var (
	catalogScanQueue      = make(chan catalogScanJob, 256)
	catalogScanQueuedMu   sync.Mutex
	catalogScanQueued     = map[string]bool{}
	catalogScanWorkerOnce sync.Once
	catalogSyncCh         = make(chan struct{}, 1)
	catalogSyncWorkerOnce sync.Once
)

func catalogSyncLibrariesAsync() {
	catalogSyncWorkerOnce.Do(func() {
		go func() {
			for range catalogSyncCh {
				_ = catalogSyncLibraries()
			}
		}()
	})
	select {
	case catalogSyncCh <- struct{}{}:
	default:
	}
}

func catalogScanJobKey(j catalogScanJob) string {
	return fmt.Sprintf("%s|%s|%s|%t|%t", j.lib.Name, j.lib.Source, j.lib.Path, j.force, j.emit)
}

func catalogEnqueueScan(lib Library, force, emit bool) {
	j := catalogScanJob{lib: lib, force: force, emit: emit}
	key := catalogScanJobKey(j)
	catalogScanQueuedMu.Lock()
	if catalogScanQueued[key] {
		catalogScanQueuedMu.Unlock()
		return
	}
	catalogScanQueued[key] = true
	catalogScanQueuedMu.Unlock()
	catalogScanWorkerOnce.Do(func() { go catalogScanWorker() })
	go func() { catalogScanQueue <- j }()
}

func catalogScanWorker() {
	for j := range catalogScanQueue {
		catalogScanLibrary(j.lib, j.force, j.emit)
		catalogScanQueuedMu.Lock()
		delete(catalogScanQueued, catalogScanJobKey(j))
		catalogScanQueuedMu.Unlock()
	}
}

func catalogUsableNow() bool {
	return catalogOn && catalogDB != nil && atomic.LoadInt32(&catalogUsable) == 1
}

// startCatalog 启动索引库：首次导入/全扫在后台跑，不阻塞服务。
func startCatalog() {
	if err := initCatalog(); err != nil {
		log.Printf("[catalog] init failed: %v", err)
		catalogOn = false
		return
	}
	if !catalogOn {
		return
	}
	go catalogBootstrap()
	if want, src := catalogWatchDesired(); want {
		if !catalogWatchStart() {
			log.Printf("[catalog] watcher start failed")
		}
	} else {
		log.Printf("[catalog] watcher disabled (source=%s)", src)
	}
}

func catalogShouldStartupScan(done bool) bool {
	if catalogSkipScanSetting() {
		return false
	}
	if !done {
		return true
	}
	return catalogScanOnStartSetting()
}

func catalogBootstrap() {
	start := time.Now()
	defer func() {
		atomic.StoreInt32(&catalogUsable, 1)
		log.Printf("[catalog] usable, bootstrap took %s", time.Since(start).Round(time.Millisecond))
		if catalogGapsWarmSetting() {
			go gapWarm()
		} else {
			log.Printf("[gaps] startup warm skipped (set catalog.gaps_warm=true or MMA_GAPS_WARM=1 to enable)")
		}
	}()
	done := catalogMeta("bootstrap_done") == "1"
	if !done && catalogSeedEmbySetting() && embyDBOK() {
		if err := catalogImportEmby(); err != nil {
			log.Printf("[catalog] emby import failed: %v", err)
		}
	}
	// 首次启动做一次全量扫描建索引；之后重启默认不再全盘扫（watcher 负责运行期增量），
	// 需要强制重扫时设置 MMA_CATALOG_SCAN_ON_START=1 或调用 /api/catalog/rescan?full=1。
	if catalogShouldStartupScan(done) {
		for _, l := range getLibraries() {
			catalogScanLibrary(l, false, false)
		}
	} else {
		reason := "index already built"
		if catalogSkipScanSetting() {
			reason = "skip_scan enabled"
		}
		log.Printf("[catalog] startup full scan skipped (%s; set MMA_CATALOG_SCAN_ON_START=1 to force)", reason)
	}
	if catalogMeta("split_numbers_v1") != "1" {
		if n := catalogMigrateSplitFolders(); n > 0 {
			log.Printf("[catalog] split migration reindexed %d multi-number folders", n)
		}
		catalogSetMeta("split_numbers_v1", "1")
	}
	catalogRecomputeStats()
	catalogCleanupDeletedMedia()
	atomic.StoreInt32(&catalogBulkDirty, 0)
	catalogFtsEnsure()
	if !done {
		catalogSetMeta("bootstrap_done", "1")
		catalogSetMeta("bootstrap_at", strconv.FormatInt(time.Now().Unix(), 10))
		log.Printf("[catalog] bootstrap done items=%d", catalogItemTotal())
	}
}

func catalogItemTotal() int64 {
	var n int64
	if catalogDB != nil {
		_ = catalogDB.QueryRow("select count(*) from item where deleted_at=0").Scan(&n)
	}
	return n
}

const catalogFtsVersion = "2"

// catalogFtsRebuildAll 全量重建 FTS；批量扫描期间会跳过逐条写 FTS，扫描结束后必须重建。
func catalogFtsRebuildAll() {
	if catalogDB == nil {
		return
	}
	start := time.Now()
	catalogWriteMu.Lock()
	tx, err := catalogDB.Begin()
	if err == nil {
		_, _ = tx.Exec("delete from item_fts")
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) select id,coalesce(title,''),coalesce(num,'') from item where deleted_at=0")
		if e := tx.Commit(); e != nil {
			err = e
		}
	}
	catalogWriteMu.Unlock()
	if err != nil {
		log.Printf("[catalog] fts rebuild failed: %v", err)
		return
	}
	catalogItemsCacheClear()
	log.Printf("[catalog] fts rebuilt all in %s", time.Since(start).Round(time.Millisecond))
}

func catalogFtsRebuildLibrary(libID int64) {
	if catalogDB == nil || libID == 0 {
		return
	}
	catalogWriteMu.Lock()
	tx, err := catalogDB.Begin()
	if err == nil {
		_, _ = tx.Exec("delete from item_fts where rowid in (select id from item where library_id=?)", libID)
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) select id,coalesce(title,''),coalesce(num,'') from item where deleted_at=0 and library_id=?", libID)
		if e := tx.Commit(); e != nil {
			err = e
		}
	}
	catalogWriteMu.Unlock()
	if err != nil {
		log.Printf("[catalog] fts rebuild lib %d failed: %v", libID, err)
		return
	}
	catalogItemsCacheClear()
}

// catalogFtsEnsure 启动时核对 FTS 与 item 数量，修复旧版本批量重扫留下的缺行。
func catalogFtsEnsure() {
	if catalogDB == nil {
		return
	}
	need := catalogMeta("fts_version") != catalogFtsVersion
	if !need {
		var active, fts int64
		_ = catalogDB.QueryRow("select count(*) from item where deleted_at=0").Scan(&active)
		_ = catalogDB.QueryRow("select count(*) from item_fts").Scan(&fts)
		need = active != fts
	}
	if !need {
		return
	}
	catalogFtsRebuildAll()
	catalogSetMeta("fts_version", catalogFtsVersion)
}

func catalogRecomputeStats() {
	if catalogDB == nil {
		return
	}
	catalogItemsCacheClear()
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	now := time.Now().Unix()
	_, _ = catalogDB.Exec("delete from lib_stat")
	_, _ = catalogDB.Exec(`insert into lib_stat(library_id,total,no_poster,no_overview,updated_at)
		select library_id, count(*),
		sum(case when has_poster=0 then 1 else 0 end),
		sum(case when has_overview=0 then 1 else 0 end), ?
		from item where deleted_at=0 group by library_id`, now)
}

func catalogUpdateLibStat(libID int64) {
	if catalogDB == nil || libID == 0 {
		return
	}
	catalogItemsCacheClear()
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	_, _ = catalogDB.Exec(`insert into lib_stat(library_id,total,no_poster,no_overview,updated_at)
		select ?, count(*), sum(case when has_poster=0 then 1 else 0 end),
		sum(case when has_overview=0 then 1 else 0 end), ?
		from item where deleted_at=0 and library_id=?
		on conflict(library_id) do update set total=excluded.total,no_poster=excluded.no_poster,no_overview=excluded.no_overview,updated_at=excluded.updated_at`,
		libID, time.Now().Unix(), libID)
}

func catalogImportEmby() error {
	if catalogDB == nil || !embyDBOK() {
		return nil
	}
	libs := getLibraries()
	libByName := map[string]Library{}
	libIDs := map[string]int64{}
	for _, l := range libs {
		libByName[l.Name] = l
		if id := catalogLibraryID(l.Name); id > 0 {
			libIDs[l.Name] = id
		}
	}
	edb, err := poolDB(EmbyDB)
	if err != nil {
		return err
	}
	rows, err := edb.Query(`select Id, Name, Path, Overview, ProductionYear, PremiereDate, DateCreated, RunTimeTicks, Width, Height, Size, Images from MediaItems where type=5 order by DateCreated asc`)
	if err != nil {
		return err
	}
	defer rows.Close()

	itemByKey := map[string]int64{}
	primaryByItem := map[int64]int64{}
	itemByPublic := map[string]int64{}
	hasPrimary := map[int64]bool{}
	tx, err := catalogDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	batch := 0
	imported := 0
	commit := func() error {
		if err := tx.Commit(); err != nil {
			return err
		}
		tx, err = catalogDB.Begin()
		return err
	}
	now := time.Now().Unix()
	for rows.Next() {
		var idRaw, name, path, overview, images sql.NullString
		var yearRaw, premiereRaw, createdRaw, runtimeRaw, widthRaw, heightRaw, sizeRaw sql.NullInt64
		if err := rows.Scan(&idRaw, &name, &path, &overview, &yearRaw, &premiereRaw, &createdRaw, &runtimeRaw, &widthRaw, &heightRaw, &sizeRaw, &images); err != nil {
			continue
		}
		p := path.String
		if p == "" {
			continue
		}
		libName := libOfPath(p, libs)
		if libName == "" {
			continue
		}
		lib, ok := libByName[libName]
		if !ok {
			continue
		}
		libID := libIDs[lib.Name]
		if libID == 0 {
			continue
		}
		hp := embyHost(p)
		root := libraryHostRoot(lib)
		relPath, err := filepath.Rel(root, hp)
		if err != nil || relPath == "." || strings.HasPrefix(relPath, "..") {
			continue
		}
		relDir := filepath.Dir(relPath)
		if relDir == "" {
			relDir = "."
		}
		key := fmt.Sprintf("%d|%s", libID, relDir)
		itemID, ok := itemByKey[key]
		nm := strings.TrimSpace(name.String)
		if nm == "" {
			nm = filepath.Base(filepath.Dir(hp))
		}
		ov := cleanPlot(overview.String)
		if !ok {
			pid := idRaw.String
			if pid == "" {
				pid = catalogHashID(lib.Name, relDir)
			}
			tags := []byte("[]")
			genres := []byte("[]")
			actors := []byte("[]")
			hasPoster := 0
			if strings.Contains(images.String, "Primary") {
				hasPoster = 1
			}
			hasOv := 0
			if ov != "" {
				hasOv = 1
			}
			var y int64
			if yearRaw.Valid {
				y = yearRaw.Int64
			}
			var prem int64
			if premiereRaw.Valid {
				prem = premiereRaw.Int64
			}
			var created int64
			if createdRaw.Valid && createdRaw.Int64 > 0 {
				created = createdRaw.Int64
			} else {
				created = now
			}
			var runtimeMin int64
			if runtimeRaw.Valid {
				runtimeMin = runtimeRaw.Int64 / 600000000
			}
			err = tx.QueryRow(`insert into item(public_id,library_id,rel_dir,title,sort_title,num,year,premiere_date,studio,runtime,overview,tags,genres,actors,date_created,updated_at,has_poster,has_overview)
				values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) returning id`,
				pid, libID, relDir, nm, nm, numOf(nm), y, prem, "", strconv.FormatInt(runtimeMin, 10), ov,
				string(tags), string(genres), string(actors), created, now, hasPoster, hasOv).Scan(&itemID)
			if err != nil {
				continue
			}
			itemByKey[key] = itemID
			imported++
		}
		itemByPublic[idRaw.String] = itemID
		base := filepath.Base(hp)
		kind := "local"
		if strings.HasSuffix(strings.ToLower(base), ".strm") {
			kind = "strm"
		}
		var w, h, sz int64
		if widthRaw.Valid {
			w = widthRaw.Int64
		}
		if heightRaw.Valid {
			h = heightRaw.Int64
		}
		if sizeRaw.Valid {
			sz = sizeRaw.Int64
		}
		lab := verLabel(base, int(w), int(h))
		isPrimary := 0
		if !hasPrimary[itemID] {
			isPrimary = 1
			hasPrimary[itemID] = true
		}
		var mid int64
		err = tx.QueryRow(`insert into media_file(item_id,rel_path,host_path,kind,size,mtime,width,height,container,version_label,is_primary)
			values(?,?,?,?,?,?,?,?,?,?,?)
			on conflict(item_id,rel_path) do update set host_path=excluded.host_path,size=excluded.size,width=excluded.width,height=excluded.height
			returning id`, itemID, base, hp, kind, sz, createdUnix(createdRaw), w, h, strings.TrimPrefix(filepath.Ext(base), "."), lab, isPrimary).Scan(&mid)
		if err == nil && isPrimary == 1 {
			primaryByItem[itemID] = mid
		}
		batch++
		if batch >= 1500 {
			if err := commit(); err != nil {
				return err
			}
			batch = 0
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// 进度导入
	if err := catalogImportEmbyProgress(itemByPublic, primaryByItem); err != nil {
		log.Printf("[catalog] progress import: %v", err)
	}
	// FTS 批量构建
	catalogWriteMu.Lock()
	_, _ = catalogDB.Exec("delete from item_fts")
	_, _ = catalogDB.Exec("insert into item_fts(rowid,title,num) select id,title,num from item where deleted_at=0")
	catalogWriteMu.Unlock()
	log.Printf("[catalog] emby import done: items=%d", imported)
	return nil
}

func createdUnix(v sql.NullInt64) int64 {
	if v.Valid && v.Int64 > 0 {
		return v.Int64
	}
	return time.Now().Unix()
}

func catalogImportEmbyProgress(itemByPublic map[string]int64, primaryByItem map[int64]int64) error {
	edb, err := poolDB(EmbyDB)
	if err != nil {
		return err
	}
	rows, err := edb.Query(`select mi.Id, ud.playbackPositionTicks, mi.RunTimeTicks, ud.LastPlayedDateInt
		from UserDatas ud join MediaItems mi on mi.UserDataKeyId = ud.UserDataKeyId
		where ud.playbackPositionTicks > 0 and mi.type = 5`)
	if err != nil {
		return err
	}
	defer rows.Close()
	tx, err := catalogDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	n := 0
	for rows.Next() {
		var idRaw sql.NullString
		var pos, dur, last sql.NullInt64
		if err := rows.Scan(&idRaw, &pos, &dur, &last); err != nil {
			continue
		}
		itemID := itemByPublic[idRaw.String]
		if itemID == 0 {
			continue
		}
		mid := primaryByItem[itemID]
		if mid == 0 {
			continue
		}
		upd := last.Int64
		if upd <= 0 {
			upd = time.Now().Unix()
		}
		_, _ = tx.Exec(`insert into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at)
			values(?,?,'default',?,?,?)
			on conflict(item_id,media_file_id,user_key) do update set position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,updated_at=excluded.updated_at`,
			itemID, mid, pos.Int64/10000, dur.Int64/10000, upd)
		n++
		if n%1000 == 0 {
			_ = tx.Commit()
			tx, _ = catalogDB.Begin()
		}
	}
	return tx.Commit()
}

func catalogHashID(libName, relDir string) string {
	sum := sha1.Sum([]byte("cat|" + libName + "|" + relDir))
	return hex.EncodeToString(sum[:])
}

func isCatalogExtraDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "trailer", "trailers", "extra", "extras", "sample", "samples", "featurette", "featurettes", "bonus", "behind the scenes":
		return true
	}
	return false
}

func findNfoFile(folder string) string {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".nfo") {
			return filepath.Join(folder, e.Name())
		}
	}
	return ""
}

func catalogIndexFolder(lib Library, folder string, force, emit bool) (bool, error) {
	if catalogDB == nil {
		return false, nil
	}
	libID := catalogSyncLibraryRow(lib)
	if libID == 0 {
		return false, nil
	}
	oldFileCount := 0
	if emit {
		relDir, rerr := filepath.Rel(libraryHostRoot(lib), folder)
		if rerr == nil && !strings.HasPrefix(relDir, "..") {
			if relDir == "." {
				relDir = "."
			}
			_ = catalogDB.QueryRow(`select count(*) from media_file where item_id in (select id from item where library_id=? and deleted_at=0 and (rel_dir=? or instr(rel_dir,?)=1))`, libID, relDir, relDir+"#").Scan(&oldFileCount)
		}
	}
	catalogWriteMu.Lock()
	tx, err := catalogDB.Begin()
	if err != nil {
		catalogWriteMu.Unlock()
		return false, err
	}
	isNew, err := catalogIndexFolderTx(tx, libID, lib, folder, force, false, false)
	if err != nil {
		_ = tx.Rollback()
		catalogWriteMu.Unlock()
		return false, err
	}
	if err := tx.Commit(); err != nil {
		catalogWriteMu.Unlock()
		return false, err
	}
	catalogWriteMu.Unlock()
	catalogItemsCacheClear()
	if emit {
		catalogAfterFolderIndex(lib, folder, isNew, oldFileCount)
	}
	return isNew, nil
}

// catalogAfterFolderIndex 在事务提交后广播 SSE，避免前端收到事件后查到未提交的旧数据。
func catalogAfterFolderIndex(lib Library, folder string, isNew bool, oldFileCount int) {
	root := libraryHostRoot(lib)
	rel, err := filepath.Rel(root, folder)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	if rel == "." {
		rel = "."
	}
	libID := catalogLibraryID(lib.Name)
	rows := catalogQueryMaps(`select i.id, i.public_id, i.title, i.num, i.overview, i.poster_ver,
		(select count(*) from media_file mf where mf.item_id=i.id) as files
		from item i where i.library_id=? and i.deleted_at=0 and (i.rel_dir=? or instr(i.rel_dir,?)=1)`, libID, rel, rel+"#")
	if len(rows) == 0 {
		return
	}
	totalFiles := 0
	for _, r := range rows {
		totalFiles += int(intval(r["files"]))
	}
	for _, r := range rows {
		pub := str(r["public_id"])
		title := str(r["title"])
		num := str(r["num"])
		posterURL := fmt.Sprintf("/api/emby/poster?id=%s&v=%d", pub, intval(r["poster_ver"]))
		action := "updated"
		if isNew && oldFileCount == 0 {
			action = "added"
		}
		sseBroadcast("item", map[string]any{
			"action": action, "id": pub, "lib": lib.Name, "num": num, "name": title, "poster": posterURL, "ts": time.Now().Unix(),
		})
		if isNew && oldFileCount == 0 {
			posterPath := catalogArtworkPath(pub, "poster")
			go notifyItemEvent(intval(r["id"]), pub, "new_item", title, lib.Name, num, posterPath, str(r["overview"]))
		}
	}
	if oldFileCount > 0 && totalFiles > oldFileCount && len(rows) > 0 {
		r := rows[0]
		pub := str(r["public_id"])
		posterPath := catalogArtworkPath(pub, "poster")
		go notifyItemEvent(intval(r["id"]), pub, "new_episode", str(r["title"]), lib.Name, str(r["num"]), posterPath, str(r["overview"]))
	}
	homeCacheInvalidatePrefix("hero:")
	homeCacheInvalidatePrefix("latest:")
}

func catalogSoftDeleteFolder(lib *Library, folder string) {
	if lib == nil {
		return
	}
	root := libraryHostRoot(*lib)
	rel, err := filepath.Rel(root, folder)
	if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
		return
	}
	libID := catalogSyncLibraryRow(*lib)
	rows := catalogQueryMaps(`select id,public_id,title,num from item where library_id=? and deleted_at=0 and (rel_dir=? or rel_dir like ? or rel_dir like ?)`, libID, rel, rel+"/%", rel+"#%")
	if len(rows) == 0 {
		return
	}
	catalogWriteMu.Lock()
	if tx, err := catalogDB.Begin(); err == nil {
		now := time.Now().Unix()
		for _, r := range rows {
			id := intval(r["id"])
			catalogDeleteItemMediaFilesTx(tx, id)
			_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, id)
			_, _ = tx.Exec("delete from item_fts where rowid=?", id)
		}
		_ = tx.Commit()
	}
	catalogWriteMu.Unlock()
	catalogUpdateLibStat(libID)
	for _, r := range rows {
		sseBroadcast("item", map[string]any{
			"action": "removed", "id": str(r["public_id"]), "lib": lib.Name, "num": str(r["num"]), "name": str(r["title"]), "ts": time.Now().Unix(),
		})
	}
	homeCacheInvalidatePrefix("hero:")
	homeCacheInvalidatePrefix("latest:")
	homeCacheInvalidatePrefix("continue:")
}

func catalogShowRootAncestor(lib *Library, folder string) string {
	if lib == nil {
		return ""
	}
	root := libraryHostRoot(*lib)
	p := filepath.Clean(folder)
	for p != "" && p != root && strings.HasPrefix(p, root+string(filepath.Separator)) {
		if _, _, ok := catalogShowRootVideos(p); ok {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	return ""
}

func catalogReindexOrDelete(lib *Library, folder string) {
	if lib == nil {
		return
	}
	if !dirExists(folder) {
		catalogSoftDeleteFolder(lib, folder)
		return
	}
	if sr := catalogShowRootAncestor(lib, folder); sr != "" {
		_, _ = catalogIndexFolder(*lib, sr, true, true)
		catalogUpdateLibStat(catalogLibraryID(lib.Name))
		return
	}
	if dirHasVideo(folder) {
		_, _ = catalogIndexFolder(*lib, folder, true, true)
		catalogUpdateLibStat(catalogLibraryID(lib.Name))
		return
	}
	found := false
	walkDepth(folder, 0, 3, func(d string) {
		if dirHasVideo(d) {
			found = true
			_, _ = catalogIndexFolder(*lib, d, true, true)
		}
	})
	if !found {
		catalogSoftDeleteFolder(lib, folder)
	} else {
		catalogUpdateLibStat(catalogLibraryID(lib.Name))
	}
}

func isSeasonFolderName(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "specials" || l == "special" {
		return true
	}
	if strings.HasPrefix(l, "season") {
		rest := strings.TrimSpace(strings.TrimPrefix(l, "season"))
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i > 0 {
			return true
		}
	}
	if len(l) >= 2 && l[0] == 's' && isDigits(l[1:]) {
		return true
	}
	return false
}

var (
	catEpisodeRe   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,3})[ ._-]*e(\d{1,4})(?:[^0-9]|$)`)
	catEpisodeOnly = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])ep?[ ._-]*(\d{1,4})(?:[^0-9]|$)`)
	catEpisodeCnRe = regexp.MustCompile(`第\s*(\d{1,4})\s*集`)
	catEpisodeBare = regexp.MustCompile(`^(\d{1,4})(?:[^0-9]|$)`)
)

// catalogEpisodeInfo 从文件名识别 S01E02 / E02 / 第2集 等分集编号。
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

func catalogFolderSeason(p string) (int, bool) {
	dir := filepath.Dir(filepath.ToSlash(p))
	parts := strings.Split(dir, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		part := strings.TrimSpace(parts[i])
		l := strings.ToLower(part)
		if l == "specials" || l == "special" {
			return 0, true
		}
		if strings.HasPrefix(l, "season") {
			rest := strings.TrimSpace(strings.TrimPrefix(l, "season"))
			j := 0
			for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
				j++
			}
			if j > 0 {
				if n, err := strconv.Atoi(rest[:j]); err == nil {
					return n, true
				}
			}
		}
		if len(l) >= 2 && l[0] == 's' && isDigits(l[1:]) {
			if n, err := strconv.Atoi(l[1:]); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

// catalogEpisodeInfoLoose 在严格识别之外，兼容剧集目录里“63 4K.strm / 58.strm”
// 这种纯数字开头的文件名。只应在已确认是剧集条目的上下文里使用。
// 季号优先取所在季目录（Season 1 / Season 2 / Specials），避免文件名里写错季号导致顺序乱。
func catalogEpisodeInfoLoose(p string) (season, episode int, ok bool) {
	if s, e, ok := catalogEpisodeInfo(p); ok {
		if fs, ok2 := catalogFolderSeason(p); ok2 {
			s = fs
		}
		return s, e, true
	}
	base := strings.TrimSpace(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
	if m := catEpisodeBare.FindStringSubmatch(base); len(m) > 1 {
		e, _ := strconv.Atoi(m[1])
		if e > 0 {
			s := 1
			if fs, ok2 := catalogFolderSeason(p); ok2 {
				s = fs
			}
			return s, e, true
		}
	}
	return 0, 0, false
}

func catalogFileLabel(f map[string]any, episodeMode bool) string {
	if episodeMode {
		if s, e, ok := catalogEpisodeInfoLoose(str(f["rel_path"])); ok {
			if s == 0 {
				return fmt.Sprintf("特别篇%d", e)
			}
			if s > 1 {
				return fmt.Sprintf("S%02dE%02d", s, e)
			}
			return fmt.Sprintf("第%d集", e)
		}
		if stem := strings.TrimSpace(catalogVideoStem(filepath.Base(str(f["rel_path"])))); stem != "" {
			return stem
		}
	}
	return catFirst(str(f["version_label"]), "默认")
}

func catalogIsShowItem(it map[string]any) bool {
	hr := strings.TrimRight(str(it["host_root"]), "/")
	rel := itemFolderRel(str(it["rel_dir"]))
	if hr == "" || rel == "" || rel == "." {
		return false
	}
	return fileExists(filepath.Join(hr, rel, "tvshow.nfo"))
}

func catalogSortEpisodeFiles(files []map[string]any) bool {
	if len(files) == 0 {
		return false
	}
	strict, loose := 0, 0
	eps := map[int]bool{}
	for _, f := range files {
		if _, e, ok := catalogEpisodeInfo(str(f["rel_path"])); ok {
			strict++
			loose++
			eps[e] = true
		} else if _, e, ok := catalogEpisodeInfoLoose(str(f["rel_path"])); ok {
			loose++
			eps[e] = true
		}
	}
	okMode := strict == len(files)
	if !okMode && len(files) > 1 {
		// 剧集目录里常混有番外、导演剪辑版、116(洗) 等特殊文件：
		// 只要大部分文件能识别出至少 2 个不同集号，就按剧集处理，未识别的放最后。
		okMode = loose >= 2 && loose*2 >= len(files) && len(eps) >= 2
	}
	if !okMode {
		return false
	}
	sort.SliceStable(files, func(i, j int) bool {
		si, ei, oki := catalogEpisodeInfoLoose(str(files[i]["rel_path"]))
		sj, ej, okj := catalogEpisodeInfoLoose(str(files[j]["rel_path"]))
		if oki != okj {
			return oki
		}
		if oki && okj {
			ki, kj := si, sj
			if ki == 0 {
				ki = 1 << 30
			}
			if kj == 0 {
				kj = 1 << 30
			}
			if ki != kj {
				return ki < kj
			}
			if ei != ej {
				return ei < ej
			}
		}
		return str(files[i]["rel_path"]) < str(files[j]["rel_path"])
	})
	return true
}

func stripYearSuffix(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, " ("); i > 0 && strings.HasSuffix(s, ")") {
		y := s[i+2 : len(s)-1]
		if len(y) == 4 && isDigits(y) {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

func catalogInsertNotification(itemID int64, pubID, title, lib, num, poster string) {
	if catalogDB == nil {
		return
	}
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	_, _ = catalogDB.Exec(`insert into notification(item_id,public_id,title,lib,num,poster,created_at,read) values(?,?,?,?,?,?,?,0)`,
		itemID, pubID, title, lib, num, poster, time.Now().Unix())
}

func catalogScanDirUnchanged(tx *sql.Tx, libID int64, relDir string, dirMtime int64) bool {
	q := `select dir_mtime from scan_dir where library_id=? and rel_dir=?`
	var m int64
	var err error
	if tx != nil {
		err = tx.QueryRow(q, libID, relDir).Scan(&m)
	} else {
		err = catalogDB.QueryRow(q, libID, relDir).Scan(&m)
	}
	if err != nil || m != dirMtime {
		return false
	}
	// 同一文件夹可能拆成多个 item（rel_dir = folder 或 folder#number）
	var n int
	q2 := `select count(*) from item where library_id=? and deleted_at=0 and (rel_dir=? or instr(rel_dir,?)=1)`
	if tx != nil {
		err = tx.QueryRow(q2, libID, relDir, relDir+"#").Scan(&n)
	} else {
		err = catalogDB.QueryRow(q2, libID, relDir, relDir+"#").Scan(&n)
	}
	return err == nil && n > 0
}

func catalogScanLibrary(lib Library, force, emit bool) {
	root := libraryHostRoot(lib)
	if root == "" || !dirExists(root) {
		return
	}
	libID := catalogSyncLibraryRow(lib)
	if libID == 0 {
		return
	}
	baseDepth := strings.Count(root, "/")
	catalogWriteMu.Lock()
	tx, err := catalogDB.Begin()
	if err != nil {
		catalogWriteMu.Unlock()
		return
	}
	pending := 0
	changed := false
	seen := map[string]bool{}
	batchStart := time.Now()
	flush := func() {
		if tx != nil {
			if e := tx.Commit(); e != nil {
				log.Printf("[catalog] scan commit %s: %v", lib.Name, e)
			}
			tx = nil
		}
		pending = 0
		batchStart = time.Now()
		catalogWriteMu.Unlock()
		// 让等待写锁的 /api/libs 同步请求有机会插入，避免一个库扫完才放锁。
		runtime.Gosched()
		catalogWriteMu.Lock()
		tx, _ = catalogDB.Begin()
	}
	filepath.Walk(root, func(dirpath string, info os.FileInfo, err error) error {
		if err != nil || !info.IsDir() {
			return nil
		}
		if dirpath != root && (strings.HasPrefix(filepath.Base(dirpath), ".") || isCatalogExtraDir(filepath.Base(dirpath))) {
			return filepath.SkipDir
		}
		if strings.Count(dirpath, "/")-baseDepth > 4 {
			if rel, e := filepath.Rel(root, dirpath); e == nil {
				seen[rel] = true
			}
			return filepath.SkipDir
		}
		relDir, rerr := filepath.Rel(root, dirpath)
		if rerr != nil || relDir == "." {
			relDir = "."
		}
		if dirpath != root {
			if _, mtime, ok := catalogShowRootVideos(dirpath); ok {
				seen[relDir] = true
				if !force && catalogScanDirUnchanged(tx, libID, relDir, mtime) {
					return filepath.SkipDir
				}
				if tx == nil {
					tx, _ = catalogDB.Begin()
				}
				if tx == nil {
					return nil
				}
				if _, e := catalogIndexFolderTx(tx, libID, lib, dirpath, force, emit, true); e != nil {
					log.Printf("[catalog] scan show %s: %v", dirpath, e)
				} else {
					pending++
					changed = true
					atomic.StoreInt32(&catalogBulkDirty, 1)
				}
				if pending >= 100 {
					flush()
				}
				return filepath.SkipDir
			}
		}
		if !force && catalogScanDirUnchanged(tx, libID, relDir, info.ModTime().Unix()) {
			seen[relDir] = true
			return nil
		}
		if dirHasVideo(dirpath) {
			seen[relDir] = true
			if tx == nil {
				tx, _ = catalogDB.Begin()
			}
			if tx == nil {
				return nil
			}
			if _, e := catalogIndexFolderTx(tx, libID, lib, dirpath, force, emit, true); e != nil {
				log.Printf("[catalog] scan %s: %v", dirpath, e)
			} else {
				pending++
				changed = true
				atomic.StoreInt32(&catalogBulkDirty, 1)
			}
			if pending >= 100 {
				flush()
			}
			// 有视频的目录也可能还有子目录（例如分卷目录里混了散文件），继续向下扫
		}
		// 即使当前目录树没有视频，也定期让出写锁，避免新增库的同步请求一直等待。
		if time.Since(batchStart) >= 150*time.Millisecond {
			flush()
		}
		return nil
	})
	if tx != nil {
		if e := tx.Commit(); e != nil {
			log.Printf("[catalog] scan commit %s: %v", lib.Name, e)
		}
	}
	catalogWriteMu.Unlock()
	if stale := catalogReconcileMissingItems(libID, seen); stale > 0 {
		changed = true
	}
	catalogUpdateLibStat(libID)
	if changed {
		catalogFtsRebuildLibrary(libID)
	}
}

// catalogReconcileMissingItems 全量扫描结束后，把磁盘上已不存在的目录对应条目软删，
// 避免删除目录后首页/搜索仍残留旧条目。
// catalogCleanupDeletedMedia 清理软删条目遗留的 media_file/字幕/单集状态，
// 避免旧行占用 host_path 唯一索引导致重新入库静默失败。
func catalogCleanupDeletedMedia() {
	if catalogDB == nil {
		return
	}
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	tx, err := catalogDB.Begin()
	if err != nil {
		return
	}
	del := func(q string, args ...any) int64 {
		r, e := tx.Exec(q, args...)
		if e != nil {
			log.Printf("[catalog] cleanup: %v", e)
			return 0
		}
		n, _ := r.RowsAffected()
		return n
	}
	var n int64
	n += del(`delete from subtitle where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
	n += del(`delete from media_user where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
	n += del(`delete from play_progress where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
	n += del(`delete from play_history where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
	n += del(`delete from media_file where item_id in (select id from item where deleted_at>0)`)
	n += del(`delete from subtitle where media_file_id not in (select id from media_file)`)
	n += del(`delete from media_user where media_file_id not in (select id from media_file)`)
	n += del(`delete from play_progress where media_file_id not in (select id from media_file)`)
	n += del(`delete from play_history where media_file_id not in (select id from media_file)`)
	if e := tx.Commit(); e != nil {
		log.Printf("[catalog] cleanup commit: %v", e)
		return
	}
	if n > 0 {
		log.Printf("[catalog] cleanup removed %d stale media rows", n)
	}
}

func catalogReconcileMissingItems(libID int64, seen map[string]bool) int {
	if catalogDB == nil || libID <= 0 {
		return 0
	}
	rows := catalogQueryMaps(`select id,rel_dir from item where library_id=? and deleted_at=0`, libID)
	stale := []int64{}
	for _, r := range rows {
		if !seen[itemFolderRel(str(r["rel_dir"]))] {
			stale = append(stale, intval(r["id"]))
		}
	}
	if len(stale) == 0 {
		return 0
	}
	catalogWriteMu.Lock()
	tx, err := catalogDB.Begin()
	if err != nil {
		catalogWriteMu.Unlock()
		return 0
	}
	now := time.Now().Unix()
	for _, id := range stale {
		catalogDeleteItemMediaFilesTx(tx, id)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", id)
	}
	if e := tx.Commit(); e != nil {
		log.Printf("[catalog] reconcile commit library %d: %v", libID, e)
		catalogWriteMu.Unlock()
		return 0
	}
	catalogWriteMu.Unlock()
	log.Printf("[catalog] reconciled %d missing items in library %d", len(stale), libID)
	return len(stale)
}

func catalogWatchRunning() bool {
	catWatch.mu.Lock()
	defer catWatch.mu.Unlock()
	return catWatch.w != nil
}

// catalogWatchSetting 读取系统配置里的实时监控开关（catalog_watch）。
func catalogWatchSetting() (bool, bool) {
	sysCfgMu.Lock()
	defer sysCfgMu.Unlock()
	v, ok := sysCfg["catalog_watch"]
	if !ok {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(str(v))) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no":
		return false, true
	}
	return false, false
}

// catalogWatchDesired 环境变量优先，其次配置文件（系统配置），最后默认开启。
func catalogWatchDesired() (bool, string) {
	if b, ok := envBoolSetting("MMA_CATALOG_WATCH"); ok {
		return b, "env"
	}
	if b, ok := catalogWatchSetting(); ok {
		return b, "config"
	}
	return true, "default"
}

func catalogWatchStart() bool {
	catalogWatchMu.Lock()
	defer catalogWatchMu.Unlock()
	catWatch.mu.Lock()
	if catWatch.w != nil {
		catWatch.mu.Unlock()
		return true
	}
	catWatch.mu.Unlock()
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("[catalog] watcher init: %v", err)
		return false
	}
	catWatch.mu.Lock()
	catWatch.w = w
	catWatch.started = time.Now()
	catWatch.roots = map[string]bool{}
	catWatch.failed = map[string]catalogWatchFailure{}
	catWatch.events = 0
	catWatch.retries = 0
	catWatch.lastEvent = time.Time{}
	catWatch.lastError = ""
	catWatch.lastErrorAt = time.Time{}
	catWatch.mu.Unlock()
	go catalogWatcherLoop(w)
	return true
}

func catalogWatchStop() bool {
	catalogWatchMu.Lock()
	defer catalogWatchMu.Unlock()
	catWatch.mu.Lock()
	w := catWatch.w
	if w == nil {
		catWatch.mu.Unlock()
		return false
	}
	catWatch.w = nil
	catWatch.started = time.Time{}
	catWatch.roots = map[string]bool{}
	catWatch.failed = map[string]catalogWatchFailure{}
	catWatch.events = 0
	catWatch.retries = 0
	catWatch.lastEvent = time.Time{}
	catWatch.lastError = ""
	catWatch.lastErrorAt = time.Time{}
	catWatch.mu.Unlock()
	_ = w.Close()
	log.Printf("[catalog] watcher stopped")
	return true
}

func catalogApplyWatchSetting() {
	if !catalogOn {
		return
	}
	want, src := catalogWatchDesired()
	if want {
		if catalogWatchStart() {
			log.Printf("[catalog] watcher enabled (source=%s)", src)
		}
		return
	}
	if catalogWatchStop() {
		log.Printf("[catalog] watcher disabled (source=%s)", src)
	}
}

var catalogWatchMu sync.Mutex

func catalogWatcherLoop(w *fsnotify.Watcher) {
	defer func() {
		catWatch.mu.Lock()
		if catWatch.w == w {
			catWatch.w = nil
		}
		catWatch.mu.Unlock()
		_ = w.Close()
	}()
	for _, l := range getLibraries() {
		root := libraryHostRoot(l)
		if root == "" || !dirExists(root) {
			continue
		}
		catalogWatchAddRoot(w, root)
	}
	log.Printf("[catalog] watcher started (%d watches)", len(w.WatchList()))
	timers := map[string]*time.Timer{}
	var tmu sync.Mutex
	schedule := func(p string) {
		tmu.Lock()
		if t, ok := timers[p]; ok {
			t.Reset(500 * time.Millisecond)
		} else {
			timers[p] = time.AfterFunc(500*time.Millisecond, func() {
				tmu.Lock()
				delete(timers, p)
				tmu.Unlock()
				catalogProcessPath(p)
			})
		}
		tmu.Unlock()
	}
	retryTicker := time.NewTicker(20 * time.Second)
	defer retryTicker.Stop()
	for {
		select {
		case <-retryTicker.C:
			catalogWatchRetryFailed(w)
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			catWatch.mu.Lock()
			catWatch.events++
			catWatch.lastEvent = time.Now()
			catWatch.mu.Unlock()
			if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename|fsnotify.Remove) == 0 {
				continue
			}
			if ev.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					catalogAddWatchDepth(w, ev.Name, 0, 3)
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
			catWatch.mu.Lock()
			catWatch.lastError = err.Error()
			catWatch.lastErrorAt = time.Now()
			catWatch.mu.Unlock()
			log.Printf("[catalog] watch error: %v", err)
		}
	}
}

type catalogWatchFailure struct {
	remaining int
	attempts  int
	last      time.Time
}

type catalogWatchState struct {
	mu          sync.Mutex
	w           *fsnotify.Watcher
	started     time.Time
	roots       map[string]bool
	failed      map[string]catalogWatchFailure
	events      int64
	retries     int64
	lastEvent   time.Time
	lastError   string
	lastErrorAt time.Time
}

var catWatch = &catalogWatchState{
	roots:  map[string]bool{},
	failed: map[string]catalogWatchFailure{},
}

func catalogAddWatchDepth(w *fsnotify.Watcher, root string, depth, maxDepth int) {
	if w == nil || depth > maxDepth || !catalogWatcherAlive(w) {
		return
	}
	root = filepath.Clean(root)
	if !dirExists(root) {
		return
	}
	if err := w.Add(root); err != nil {
		catWatch.mu.Lock()
		f := catWatch.failed[root]
		f.remaining = maxDepth - depth
		if f.remaining < 0 {
			f.remaining = 0
		}
		f.attempts++
		f.last = time.Now()
		catWatch.failed[root] = f
		catWatch.lastError = err.Error()
		catWatch.lastErrorAt = time.Now()
		catWatch.mu.Unlock()
		if n := atomic.AddInt32(&watchErrLogs, 1); n <= 5 {
			log.Printf("[catalog] watch add %s: %v", root, err)
		}
		return
	}
	catWatch.mu.Lock()
	if _, wasFailed := catWatch.failed[root]; wasFailed {
		delete(catWatch.failed, root)
		log.Printf("[catalog] watch retry ok: %s", root)
	}
	catWatch.mu.Unlock()
	if depth == maxDepth {
		return
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() {
			catalogAddWatchDepth(w, filepath.Join(root, e.Name()), depth+1, maxDepth)
		}
	}
}

func catalogWatcherAlive(w *fsnotify.Watcher) bool {
	catWatch.mu.Lock()
	defer catWatch.mu.Unlock()
	return w != nil && catWatch.w == w
}

func catalogWatchAddRoot(w *fsnotify.Watcher, root string) {
	root = filepath.Clean(root)
	if w == nil || root == "" || root == "." || !dirExists(root) || !catalogWatcherAlive(w) {
		return
	}
	catWatch.mu.Lock()
	catWatch.roots[root] = true
	catWatch.mu.Unlock()
	catalogAddWatchDepth(w, root, 0, 3)
}

func catalogWatchRetryFailed(w *fsnotify.Watcher) {
	if w == nil {
		return
	}
	catWatch.mu.Lock()
	items := make(map[string]catalogWatchFailure, len(catWatch.failed))
	for p, f := range catWatch.failed {
		items[p] = f
	}
	catWatch.mu.Unlock()
	for p, f := range items {
		if !dirExists(p) {
			catWatch.mu.Lock()
			delete(catWatch.failed, p)
			catWatch.mu.Unlock()
			continue
		}
		catWatch.mu.Lock()
		catWatch.retries++
		catWatch.mu.Unlock()
		catalogAddWatchDepth(w, p, 0, f.remaining)
	}
}

func catalogWatchRefresh() {
	catWatch.mu.Lock()
	w := catWatch.w
	old := map[string]bool{}
	for r := range catWatch.roots {
		old[r] = true
	}
	catWatch.mu.Unlock()
	if w == nil {
		return
	}
	want := map[string]bool{}
	roots := []string{}
	for _, l := range getLibraries() {
		root := libraryHostRoot(l)
		if root == "" || !dirExists(root) {
			continue
		}
		roots = append(roots, filepath.Clean(root))
	}
	sort.Strings(roots)
	for _, root := range roots {
		nested := false
		for _, parent := range roots {
			if parent != root && strings.HasPrefix(root, parent+string(filepath.Separator)) {
				nested = true
				break
			}
		}
		if !nested {
			want[root] = true
		}
	}
	// 只给新增的库根目录补 watch，避免每次保存媒体库都把 30 个库、
	// 18 万个子目录重新 walk 一遍（/api/libs 会卡 8 秒以上）。
	for root := range want {
		if old[root] {
			continue
		}
		catalogWatchAddRoot(w, root)
	}
	removed := map[string]bool{}
	for r := range old {
		if !want[r] {
			removed[r] = true
		}
	}
	if len(removed) > 0 {
		paths := w.WatchList()
		for _, p := range paths {
			p = filepath.Clean(p)
			for r := range removed {
				if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
					_ = w.Remove(p)
					break
				}
			}
		}
	}
	catWatch.mu.Lock()
	for r := range removed {
		delete(catWatch.roots, r)
	}
	for r := range want {
		catWatch.roots[r] = true
	}
	for p := range catWatch.failed {
		under := false
		for r := range want {
			if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
				under = true
				break
			}
		}
		if !under {
			delete(catWatch.failed, p)
		}
	}
	catWatch.mu.Unlock()
}

func handleCatalogWatchStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		sendErr(w, 405, "method not allowed")
		return
	}
	catWatch.mu.Lock()
	ws := catWatch.w
	started := catWatch.started
	roots := make([]string, 0, len(catWatch.roots))
	for p := range catWatch.roots {
		roots = append(roots, p)
	}
	sort.Strings(roots)
	failed := make([]map[string]any, 0, len(catWatch.failed))
	for p, f := range catWatch.failed {
		failed = append(failed, map[string]any{
			"path":            p,
			"attempts":        f.attempts,
			"remaining_depth": f.remaining,
			"last":            f.last.Format(time.RFC3339),
		})
	}
	sort.Slice(failed, func(i, j int) bool {
		return failed[i]["path"].(string) < failed[j]["path"].(string)
	})
	retries := catWatch.retries
	events := catWatch.events
	lastEvent := catWatch.lastEvent
	lastErr := catWatch.lastError
	lastErrAt := catWatch.lastErrorAt
	catWatch.mu.Unlock()
	watches := 0
	if ws != nil {
		watches = len(ws.WatchList())
	}
	maxWatches := 0
	if b, err := os.ReadFile("/proc/sys/fs/inotify/max_user_watches"); err == nil {
		maxWatches, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	out := map[string]any{
		"enabled":          ws != nil,
		"watches":          watches,
		"max_user_watches": maxWatches,
		"roots":            roots,
		"failed":           failed,
		"failed_count":     len(failed),
		"retries":          retries,
		"events":           events,
	}
	if !started.IsZero() {
		out["started_at"] = started.Format(time.RFC3339)
	}
	if !lastEvent.IsZero() {
		out["last_event"] = lastEvent.Format(time.RFC3339)
	}
	if lastErr != "" {
		out["last_error"] = lastErr
	}
	if !lastErrAt.IsZero() {
		out["last_error_at"] = lastErrAt.Format(time.RFC3339)
	}
	sendJSON(w, 200, out)
}

func catalogProcessPath(p string) {
	p = filepath.Clean(p)
	if isCatalogExtraDir(filepath.Base(p)) {
		return
	}
	lib := catalogLibByHostFolder(p)
	if lib == nil {
		return
	}
	if !dirExists(p) {
		// 文件被删：重新索引父目录（可能只是少了一个版本）；目录被删：软删除整棵子树。
		if isVideo(filepath.Base(p)) {
			parent := filepath.Dir(p)
			if plib := catalogLibByHostFolder(parent); plib != nil {
				catalogReindexOrDelete(plib, parent)
			}
			return
		}
		catalogSoftDeleteFolder(lib, p)
		return
	}
	catalogReindexOrDelete(lib, p)
}

// ---------------- 查询 ----------------

func catalogQueryMaps(q string, args ...any) []map[string]any {
	if catalogDB == nil {
		return nil
	}
	rows, err := catalogDB.Query(q, args...)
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
		if rows.Scan(ptrs...) != nil {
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

func catalogOverview() map[string]any {
	rows := catalogQueryMaps(`select l.name, coalesce(s.total,0) as total, coalesce(s.no_poster,0) as np, coalesce(s.no_overview,0) as no
		from library l left join lib_stat s on s.library_id=l.id where l.enabled=1 order by l.id`)
	libsOut := []map[string]any{}
	total, np, no := int64(0), int64(0), int64(0)
	for _, r := range rows {
		c := intval(r["total"])
		libsOut = append(libsOut, map[string]any{"name": str(r["name"]), "total": c, "no_poster": intval(r["np"]), "no_overview": intval(r["no"])})
		total += c
		np += intval(r["np"])
		no += intval(r["no"])
	}
	return map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libsOut, "ts": float64(time.Now().Unix())}
}

func catalogPremiereText(v any) string {
	switch x := v.(type) {
	case int64:
		if x > 0 {
			return time.Unix(x, 0).Format("2006-01-02")
		}
	case float64:
		if x > 0 {
			return time.Unix(int64(x), 0).Format("2006-01-02")
		}
	case string:
		s := strings.TrimSpace(x)
		if s != "" && s != "0000-00-00" {
			return s
		}
	case []byte:
		s := strings.TrimSpace(string(x))
		if s != "" && s != "0000-00-00" {
			return s
		}
	}
	return ""
}

func catalogItemMap(r map[string]any) map[string]any {
	id := str(r["public_id"])
	hostPath := str(r["host_path"])
	folder := filepath.Dir(hostPath)
	mdc := catalogMdcFields(folder, str(r["num"]), filepath.Base(hostPath))
	return map[string]any{
		"id": id, "name": str(r["title"]), "path": hostPath, "folder": folder,
		"lib": str(r["lib"]), "num": str(r["num"]),
		"year": intval(r["year"]), "premiere": catalogPremiereText(r["premiere_date"]),
		"has_poster": intval(r["has_poster"]) > 0, "has_overview": intval(r["has_overview"]) > 0,
		"has_nfo": intval(r["nfo_mtime"]) > 0 || intval(r["has_overview"]) > 0, "has_poster_file": intval(r["has_poster"]) > 0,
		"mdc_id": mdc["mdc_id"], "mdc_number": mdc["mdc_number"], "mdc_lib": mdc["mdc_lib"],
		"mdc_state": mdc["mdc_state"], "mdc_status": mdc["mdc_status"], "mdc_stage": mdc["mdc_stage"],
		"mdc_error": mdc["mdc_error"],
		"poster":    fmt.Sprintf("/api/emby/poster?id=%s&v=2", id),
		"local":     true,
	}
}

var catalogItemsCache = struct {
	sync.Mutex
	m map[string]catalogItemsCacheEntry
}{m: map[string]catalogItemsCacheEntry{}}

type catalogItemsCacheEntry struct {
	at  time.Time
	val map[string]any
}

func catalogItemsCacheClear() {
	catalogItemsCache.Lock()
	catalogItemsCache.m = map[string]catalogItemsCacheEntry{}
	catalogItemsCache.Unlock()
}

func catalogItems(lib, filter, term string, page, size int) map[string]any {
	ck := fmt.Sprintf("%s|%s|%s|%d|%d", lib, filter, term, page, size)
	catalogItemsCache.Lock()
	if hit, ok := catalogItemsCache.m[ck]; ok && time.Since(hit.at) < 30*time.Second {
		catalogItemsCache.Unlock()
		return hit.val
	}
	catalogItemsCache.Unlock()
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	if lib != "" {
		where = append(where, "l.name=?")
		args = append(args, lib)
	}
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
			where = append(where, "i.id in (select rowid from item_fts where item_fts match ?)")
			args = append(args, q)
		} else {
			like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
			where = append(where, "(i.title like ? or i.num like ?)")
			args = append(args, like, like)
		}
	}
	wq := strings.Join(where, " and ")
	var total int64
	fastCount := false
	if term == "" && filter == "all" {
		if lib != "" {
			_ = catalogDB.QueryRow(`select coalesce(s.total,0) from library l left join lib_stat s on s.library_id=l.id where l.name=? and l.enabled=1`, lib).Scan(&total)
		} else {
			_ = catalogDB.QueryRow(`select coalesce(sum(s.total),0) from library l join lib_stat s on s.library_id=l.id where l.enabled=1`).Scan(&total)
		}
		fastCount = true
	}
	if !fastCount {
		_ = catalogDB.QueryRow("select count(*) from item i join library l on l.id=i.library_id where "+wq, args...).Scan(&total)
	}
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := catalogQueryMaps(`select i.*, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from item i join library l on l.id=i.library_id where `+wq+` order by i.sort_title, i.id limit ? offset ?`, args2...)
	items := make([]map[string]any, 0, len(rows))
	// 分集识别：一次查出当前页所有 media_file，按文件名判断剧集及集数
	mediaCount := map[int64]int{}
	episodeCount := map[int64]int{}
	if len(rows) > 0 {
		ids := make([]string, 0, len(rows))
		idArgs := make([]any, 0, len(rows))
		for _, r := range rows {
			id := intval(r["id"])
			ids = append(ids, "?")
			idArgs = append(idArgs, id)
		}
		mfs := catalogQueryMaps(`select item_id, rel_path from media_file where item_id in (`+strings.Join(ids, ",")+`)`, idArgs...)
		for _, mf := range mfs {
			id := intval(mf["item_id"])
			mediaCount[id]++
			if _, _, ok := catalogEpisodeInfo(str(mf["rel_path"])); ok {
				episodeCount[id]++
			}
		}
	}
	for _, r := range rows {
		it := catalogItemMap(r)
		id := intval(r["id"])
		mc, ec := mediaCount[id], episodeCount[id]
		it["media_count"] = mc
		it["episode_count"] = ec
		it["is_series"] = mc > 0 && ec > 0
		items = append(items, it)
	}
	out := map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": ""}
	catalogItemsCache.Lock()
	catalogItemsCache.m[ck] = catalogItemsCacheEntry{at: time.Now(), val: out}
	if len(catalogItemsCache.m) > 80 {
		catalogItemsCache.m = map[string]catalogItemsCacheEntry{ck: {at: time.Now(), val: out}}
	}
	catalogItemsCache.Unlock()
	return out
}

func catalogFavorites(page, size int, term string) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 60
	}
	if size > 200 {
		size = 200
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "u.user_key='default'", "u.favorite=1"}
	args := []any{}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(i.title like ? or i.num like ?)")
		args = append(args, like, like)
	}
	wq := strings.Join(where, " and ")
	base := ` from item i join library l on l.id=i.library_id join item_user u on u.item_id=i.id where ` + wq
	var total int64
	_ = catalogDB.QueryRow("select count(*)"+base, args...).Scan(&total)
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows := catalogQueryMaps(`select i.*, l.name as lib, u.updated_at as favorited_at,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path`+
		base+` order by u.updated_at desc, i.date_created desc limit ? offset ?`, args2...)
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		it := catalogItemMap(r)
		it["favorited_at"] = intval(r["favorited_at"])
		items = append(items, it)
	}
	return map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": ""}
}

func handleFavorites(w http.ResponseWriter, r *http.Request) {
	if !catalogUsableNow() {
		sendJSON(w, 200, map[string]any{"total": 0, "page": 1, "size": 60, "items": []any{}, "sid": ""})
		return
	}
	page, _ := strconv.Atoi(queryParam(r, "page", "1"))
	size, _ := strconv.Atoi(queryParam(r, "size", "60"))
	term := strings.TrimSpace(queryParam(r, "q", ""))
	sendJSON(w, 200, catalogFavorites(page, size, term))
}

func catalogHomeLatest(limit int) map[string]any {
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	scope := "today"
	cutoff := dayStart
	var total int64
	_ = catalogDB.QueryRow("select count(distinct i.title) from item i join library l on l.id=i.library_id where i.deleted_at=0 and l.enabled=1 and i.has_poster=1 and i.date_created>=?", cutoff).Scan(&total)
	if total == 0 {
		scope = "week"
		cutoff = dayStart - 6*86400
		_ = catalogDB.QueryRow("select count(distinct i.title) from item i join library l on l.id=i.library_id where i.deleted_at=0 and l.enabled=1 and i.has_poster=1 and i.date_created>=?", cutoff).Scan(&total)
	}
	rows := catalogQueryMaps(`select i.public_id, i.title, i.num, i.date_created, l.name as lib
		from item i join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1 and i.has_poster=1 and i.date_created>=? order by i.date_created desc limit 400`, cutoff)
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := str(r["title"])
		if nm == "" || seen[nm] {
			continue
		}
		seen[nm] = true
		ts := intval(r["date_created"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		id := str(r["public_id"])
		items = append(items, map[string]any{
			"id": id, "name": nm, "lib": str(r["lib"]), "date": date, "num": catFirst(str(r["num"]), numOf(nm)),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id),
		})
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": "", "total": total, "scope": scope}
}

func catalogHomeContinue(limit int) map[string]any {
	base := `from play_progress p join item i on i.id=p.item_id join library l on l.id=i.library_id
		left join item_user u on u.item_id=i.id and u.user_key='default'
		where i.deleted_at=0 and l.enabled=1 and p.user_key='default' and coalesce(u.played,0)=0
		and p.media_file_id=(select p2.media_file_id from play_progress p2 where p2.item_id=p.item_id and p2.user_key='default' order by p2.updated_at desc, p2.media_file_id desc limit 1)`
	rows := catalogQueryMaps(`select i.public_id, i.title, i.num, l.name as lib, p.position_ms, p.duration_ms
		`+base+` order by p.updated_at desc limit ?`, limit)
	items := []map[string]any{}
	for _, r := range rows {
		pos, dur := intval(r["position_ms"]), intval(r["duration_ms"])
		pct := 0
		if dur > 0 {
			pct = int(float64(pos) / float64(dur) * 100)
			if pct > 99 {
				pct = 99
			}
			if pct < 0 {
				pct = 0
			}
		}
		id := str(r["public_id"])
		items = append(items, map[string]any{
			"id": id, "name": str(r["title"]), "lib": str(r["lib"]), "num": catFirst(str(r["num"]), numOf(str(r["title"]))),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id), "progress": pct,
			"position_ticks": pos * 10000, "duration_ticks": dur * 10000,
		})
	}
	total := len(items)
	if q := catalogQueryMaps(`select count(*) as n ` + base); len(q) > 0 {
		total = int(intval(q[0]["n"]))
	}
	return map[string]any{"items": items, "ts": float64(time.Now().Unix()), "sid": "", "total": total}
}

func catalogHomeHero(limit int) map[string]any {
	now := time.Now()
	cutoff := now.Add(-7 * 24 * time.Hour).Unix()
	rows := catalogQueryMaps(`select i.public_id, i.title, i.num, i.year, i.runtime, i.overview, i.date_created, l.name as lib,
		exists(select 1 from artwork a where a.item_id=i.id and a.kind='backdrop') as has_backdrop
		from item i join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1 and i.has_poster=1 and i.date_created>=? order by i.date_created desc limit 300`, cutoff)
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := str(r["title"])
		if nm == "" || seen[nm] {
			continue
		}
		seen[nm] = true
		id := str(r["public_id"])
		ts := intval(r["date_created"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		poster := fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
		bg := poster
		if intval(r["has_backdrop"]) == 1 {
			bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop&v=2", id)
		}
		items = append(items, map[string]any{
			"id": id, "name": nm, "lib": str(r["lib"]), "date": date, "num": catFirst(str(r["num"]), numOf(nm)),
			"poster": poster, "bg": bg, "plot": cleanPlot(str(r["overview"])), "year": str(r["year"]),
			"runtime": str(r["runtime"]), "studio": "", "tags": []string{},
		})
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": ""}
}

func catalogHomeLibLatest(libname string, limit int) map[string]any {
	query := func(requirePoster bool) []map[string]any {
		posterCond := ""
		if requirePoster {
			posterCond = " and i.has_poster=1"
		}
		return catalogQueryMaps(`select i.public_id, i.title, i.num, i.date_created, i.has_poster,
			exists(select 1 from artwork a where a.item_id=i.id and a.kind='backdrop') as has_backdrop
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1`+posterCond+` and l.name=? order by i.date_created desc limit 120`, libname)
	}
	rows := query(true)
	if len(rows) == 0 {
		rows = query(false)
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := str(r["title"])
		if nm == "" || seen[nm] {
			continue
		}
		seen[nm] = true
		id := str(r["public_id"])
		ts := intval(r["date_created"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		poster := ""
		if intval(r["has_poster"]) == 1 {
			poster = fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
		}
		bg := poster
		if intval(r["has_backdrop"]) == 1 {
			bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop&v=2", id)
		}
		items = append(items, map[string]any{
			"id": id, "name": nm, "lib": libname, "date": date, "num": catFirst(str(r["num"]), numOf(nm)),
			"poster": poster, "bg": bg,
		})
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "lib": libname, "ts": float64(time.Now().Unix()), "sid": ""}
}

func catalogItemByPublic(pub string) map[string]any {
	if catalogDB == nil || pub == "" {
		return nil
	}
	rows := catalogQueryMaps(`select i.*, l.name as lib, l.source as lib_source, l.host_root as host_root
		from item i join library l on l.id=i.library_id where i.public_id=? and i.deleted_at=0 and l.enabled=1 limit 1`, pub)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func catalogVersionNum(f map[string]any, itemNum string) string {
	rel := str(f["rel_path"])
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if n := numOf(base); n != "" {
		return n
	}
	if n := numOf(filepath.Base(filepath.Dir(rel))); n != "" {
		return n
	}
	return itemNum
}

func catalogVersionTag(f map[string]any) string {
	base := filepath.Base(str(f["rel_path"]))
	if vl := str(f["version_label"]); vl != "" && vl != "默认" {
		return vl
	}
	if tag := verLabel(base, int(intval(f["width"])), int(intval(f["height"]))); tag != "" && tag != "默认" {
		return tag
	}
	low := strings.ToLower(base)
	parts := []string{}
	if strings.Contains(low, "4k") || strings.Contains(low, "2160p") {
		parts = append(parts, "4K")
	} else if strings.Contains(low, "1080p") {
		parts = append(parts, "1080p")
	} else if strings.Contains(low, "720p") {
		parts = append(parts, "720p")
	}
	if strings.Contains(low, "ltx") || strings.Contains(low, "破解") || strings.Contains(low, "流出") {
		parts = append(parts, "破解")
	}
	if strings.Contains(low, "无码") || strings.Contains(low, "uncensored") {
		parts = append(parts, "无码")
	}
	if strings.Contains(low, "中字") || strings.Contains(low, "chs") || strings.Contains(low, "cht") || strings.Contains(low, "sub") {
		parts = append(parts, "中字")
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}
	return "默认"
}

func catalogArtworkPathFile(pub, kind string, fid int64) string {
	it := catalogItemByPublic(pub)
	if it == nil || fid <= 0 {
		return ""
	}
	rows := catalogQueryMaps("select host_path from media_file where id=? and item_id=? limit 1", fid, intval(it["id"]))
	if len(rows) == 0 {
		return ""
	}
	folder := filepath.Dir(str(rows[0]["host_path"]))
	if kind == "poster" {
		names := []string{}
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				names = append(names, e.Name())
			}
		}
		if p := findPoster(folder, names); p != "" {
			return p
		}
		return ""
	}
	return findArt(folder, []string{"fanart", "backdrop", "thumb"})
}

func catalogVersionPoster(pub string, fid int64, fallback string) (string, string) {
	if fid > 0 && catalogArtworkPathFile(pub, "poster", fid) != "" {
		return fmt.Sprintf("/api/emby/poster?id=%s&v=2&fid=%d", pub, fid), "version"
	}
	return fallback, "item"
}

func catalogVersionUserState(v map[string]any, fid int64, mu, pr map[string]any) {
	v["file_id"] = fid
	fav, played := false, false
	if mu != nil {
		fav = intval(mu["favorite"]) == 1
		played = intval(mu["played"]) == 1
	}
	v["favorite"] = fav
	v["played"] = played
	var pos, dur int64
	if pr != nil {
		pos = intval(pr["position_ms"])
		dur = intval(pr["duration_ms"])
	}
	v["progress_ms"] = pos
	v["duration_ms"] = dur
	pct := int64(0)
	if dur > 0 {
		pct = pos * 100 / dur
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
	}
	v["progress_pct"] = pct
}

func catalogDetail(pub string) map[string]any {
	it := catalogItemByPublic(pub)
	if it == nil {
		return nil
	}
	itemID := intval(it["id"])
	files := catalogQueryMaps(`select * from media_file where item_id=? order by is_primary desc, id`, itemID)
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	mediaState := map[int64]map[string]any{}
	for _, r := range catalogQueryMaps("select media_file_id, favorite, played from media_user where item_id=? and user_key='default'", itemID) {
		mediaState[intval(r["media_file_id"])] = r
	}
	progressState := map[int64]map[string]any{}
	for _, r := range catalogQueryMaps("select media_file_id, position_ms, duration_ms from play_progress where item_id=? and user_key='default'", itemID) {
		progressState[intval(r["media_file_id"])] = r
	}
	itemNum := catFirst(str(it["num"]), numOf(str(it["title"])))
	itemPoster := fmt.Sprintf("/api/emby/poster?id=%s&v=%d", pub, intval(it["poster_ver"]))
	versions := []map[string]any{}
	var primaryHost string
	var width, height, size int64
	for _, f := range files {
		fid := intval(f["id"])
		subs := catalogQueryMaps("select * from subtitle where media_file_id=?", fid)
		host := str(f["host_path"])
		if primaryHost == "" {
			primaryHost = host
			width, height, size = intval(f["width"]), intval(f["height"]), intval(f["size"])
		}
		v := map[string]any{
			"id": pub, "file": str(f["rel_path"]), "label": catalogFileLabel(f, episodeMode),
			"kind": str(f["kind"]), "size": intval(f["size"]), "width": intval(f["width"]), "height": intval(f["height"]),
			"extZh": len(subs) > 0, "current": intval(f["is_primary"]) == 1,
		}
		vNum := catalogVersionNum(f, itemNum)
		vTag := catalogVersionTag(f)
		vPoster, vScope := catalogVersionPoster(pub, fid, itemPoster)
		v["num"] = vNum
		v["version_tag"] = vTag
		v["poster"] = vPoster
		v["poster_scope"] = vScope
		v["has_poster"] = intval(it["has_poster"]) > 0 || vScope == "version"
		v["has_overview"] = intval(it["has_overview"]) > 0
		v["path"] = host
		v["folder"] = filepath.Dir(host)
		catalogVersionUserState(v, fid, mediaState[fid], progressState[fid])
		if episodeMode {
			s, e, _ := catalogEpisodeInfoLoose(str(f["rel_path"]))
			v["season"] = s
			v["episode"] = e
			v["episode_code"] = fmt.Sprintf("S%02dE%02d", s, e)
		}
		versions = append(versions, v)
	}
	poster := itemPoster
	backdrop := ""
	if len(catalogQueryMaps("select 1 from artwork where item_id=? and kind='backdrop' limit 1", itemID)) > 0 {
		backdrop = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop", pub)
	}
	lib := str(it["lib"])
	var fav, played int64
	_ = catalogDB.QueryRow("select favorite, played from item_user where item_id=? and user_key='default'", itemID).Scan(&fav, &played)
	if episodeMode && len(versions) > 0 {
		all := true
		for _, v := range versions {
			if p, _ := v["played"].(bool); !p {
				all = false
				break
			}
		}
		if all {
			played = 1
		} else {
			played = 0
		}
	}
	prem := ""
	if pd := intval(it["premiere_date"]); pd > 0 {
		prem = time.Unix(pd, 0).Format("2006-01-02")
	}
	out := map[string]any{
		"id": pub, "name": str(it["title"]), "lib": lib, "plot": str(it["overview"]),
		"year": str(it["year"]), "premiere": prem, "studio": str(it["studio"]), "runtime": str(it["runtime"]),
		"num":  catFirst(str(it["num"]), numOf(str(it["title"]))),
		"tags": jsonStrArr(str(it["tags"])), "genres": jsonStrArr(str(it["genres"])), "actors": jsonStrArr(str(it["actors"])),
		"path": primaryHost, "folder": filepath.Dir(primaryHost), "poster": poster, "backdrop": backdrop,
		"has_nfo": intval(it["nfo_mtime"]) > 0 || intval(it["has_overview"]) > 0, "has_poster": intval(it["has_poster"]) > 0, "has_overview": intval(it["has_overview"]) > 0, "width": width, "height": height,
		"original": str(it["original"]), "series": str(it["series"]), "label": str(it["label"]), "publisher": str(it["publisher"]),
		"size": size, "versions": versions, "episode_mode": episodeMode,
		"favorite": fav == 1, "played": played == 1,
	}
	for k, v := range catalogMdcFields(filepath.Dir(primaryHost), itemNum, filepath.Base(primaryHost)) {
		out[k] = v
	}
	return out
}

func jsonStrArr(s string) []string {
	out := []string{}
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func catalogPlay(pub, ver string) (map[string]any, error) {
	it := catalogItemByPublic(pub)
	if it == nil {
		return nil, fmt.Errorf("item not found")
	}
	itemID := intval(it["id"])
	files := catalogQueryMaps(`select * from media_file where item_id=? order by is_primary desc, id`, itemID)
	if len(files) == 0 {
		return nil, fmt.Errorf("no media file")
	}
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	mediaState := map[int64]map[string]any{}
	for _, r := range catalogQueryMaps("select media_file_id, favorite, played from media_user where item_id=? and user_key='default'", itemID) {
		mediaState[intval(r["media_file_id"])] = r
	}
	progressState := map[int64]map[string]any{}
	for _, r := range catalogQueryMaps("select media_file_id, position_ms, duration_ms from play_progress where item_id=? and user_key='default'", itemID) {
		progressState[intval(r["media_file_id"])] = r
	}
	itemNum := catFirst(str(it["num"]), numOf(str(it["title"])))
	itemPoster := fmt.Sprintf("/api/emby/poster?id=%s&v=%d", pub, intval(it["poster_ver"]))
	chosen := catalogPickFile(files, ver)
	if chosen == nil {
		chosen = files[0]
	}
	hostFile := str(chosen["host_path"])
	src := srcForHostFile(hostFile)
	if src == "" {
		return nil, fmt.Errorf("没有可播放的源: %s", hostFile)
	}
	if strings.HasPrefix(src, "/api/emby/media") {
		src = "/api/stream?id=" + urlQ(pub)
		if ver != "" {
			src += "&ver=" + urlQ(filepath.ToSlash(str(chosen["rel_path"])))
		}
	}
	versions := []map[string]any{}
	for _, f := range files {
		subs := catalogQueryMaps("select 1 from subtitle where media_file_id=? limit 1", intval(f["id"]))
		v := map[string]any{
			"id": pub, "file": str(f["rel_path"]), "label": catalogFileLabel(f, episodeMode),
			"kind": str(f["kind"]), "size": intval(f["size"]), "width": intval(f["width"]), "height": intval(f["height"]),
			"extZh": len(subs) > 0, "current": intval(f["id"]) == intval(chosen["id"]),
		}
		fid := intval(f["id"])
		vNum := catalogVersionNum(f, itemNum)
		vTag := catalogVersionTag(f)
		vPoster, vScope := catalogVersionPoster(pub, fid, itemPoster)
		v["num"] = vNum
		v["version_tag"] = vTag
		v["poster"] = vPoster
		v["poster_scope"] = vScope
		v["has_poster"] = intval(it["has_poster"]) > 0 || vScope == "version"
		v["has_overview"] = intval(it["has_overview"]) > 0
		v["path"] = str(f["host_path"])
		v["folder"] = filepath.Dir(str(f["host_path"]))
		catalogVersionUserState(v, fid, mediaState[fid], progressState[fid])
		if episodeMode {
			s, e, _ := catalogEpisodeInfoLoose(str(f["rel_path"]))
			v["season"] = s
			v["episode"] = e
			v["episode_code"] = fmt.Sprintf("S%02dE%02d", s, e)
		}
		versions = append(versions, v)
	}
	subsOut := []map[string]any{}
	for i, s := range catalogQueryMaps("select * from subtitle where media_file_id=? order by rel_path", intval(chosen["id"])) {
		subsOut = append(subsOut, map[string]any{
			"file": str(s["rel_path"]), "label": catFirst(str(s["label"]), "外挂字幕"), "lang": str(s["lang"]),
			"url": "/api/catalog/subtitle?id=" + urlQ(pub) + "&file=" + urlQ(str(s["rel_path"])) + "&fid=" + strconv.FormatInt(intval(chosen["id"]), 10), "default": i == 0,
		})
	}
	var pos int64
	_ = catalogDB.QueryRow("select position_ms from play_progress where item_id=? and media_file_id=? and user_key='default'", itemID, intval(chosen["id"])).Scan(&pos)
	vcodec, acodec, tag := probeMediaCodec(hostFile)
	selNum := catalogVersionNum(chosen, itemNum)
	selTag := catalogVersionTag(chosen)
	selPoster, selScope := catalogVersionPoster(pub, intval(chosen["id"]), itemPoster)
	return map[string]any{
		"ok": true, "id": pub, "name": str(it["title"]), "lib": str(it["lib"]), "src": src,
		"codec": vcodec, "acodec": acodec, "codec_tag": tag,
		"width": intval(chosen["width"]), "height": intval(chosen["height"]),
		"container": str(chosen["container"]), "duration_ticks": int64(0), "position_ticks": pos * 10000,
		"file": filepath.Base(hostFile), "versions": versions, "episode_mode": episodeMode, "offline": true, "subtitles": subsOut,
		"num": selNum, "version_tag": selTag, "poster": selPoster, "poster_scope": selScope,
	}, nil
}

func catalogArtworkPath(pub, kind string) string {
	it := catalogItemByPublic(pub)
	if it == nil {
		return ""
	}
	itemID := intval(it["id"])
	files := catalogQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", itemID)
	if len(files) == 0 {
		return ""
	}
	folder := filepath.Dir(str(files[0]["host_path"]))
	if hr := strings.TrimRight(str(it["host_root"]), "/"); hr != "" {
		if rel := itemFolderRel(str(it["rel_dir"])); rel != "" && rel != "." {
			folder = filepath.Join(hr, rel)
		}
	}
	rows := catalogQueryMaps("select rel_path from artwork where item_id=? and kind=? limit 1", itemID, kind)
	if len(rows) > 0 {
		if p := filepath.Join(folder, str(rows[0]["rel_path"])); fileExists(p) {
			return p
		}
	}
	// 兜底直接看本地文件夹，兼容 artwork 表尚未补全的旧条目
	if kind == "poster" {
		names := []string{}
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				names = append(names, e.Name())
			}
		}
		if p := findPoster(folder, names); p != "" {
			return p
		}
	} else {
		if p := findArt(folder, []string{"fanart", "backdrop", "thumb"}); p != "" {
			return p
		}
	}
	return ""
}

func handleCatalogStatus(w http.ResponseWriter, r *http.Request) {
	if !catalogOn || catalogDB == nil {
		sendJSON(w, 200, map[string]any{"enabled": false})
		return
	}
	var items, files, subs, notifs int64
	_ = catalogDB.QueryRow("select count(*) from item where deleted_at=0").Scan(&items)
	_ = catalogDB.QueryRow("select count(*) from media_file").Scan(&files)
	_ = catalogDB.QueryRow("select count(*) from subtitle").Scan(&subs)
	_ = catalogDB.QueryRow("select count(*) from notification where read=0").Scan(&notifs)
	sendJSON(w, 200, map[string]any{
		"enabled": true, "usable": catalogUsableNow(), "items": items, "files": files, "subtitles": subs,
		"unread": notifs, "bootstrap_done": catalogMeta("bootstrap_done"), "last_scan": catalogMeta("bootstrap_at"),
		"db":         CatalogDBPath,
		"started_at": catalogBootAt.Unix(),
	})
}

func handleCatalogRescan(w http.ResponseWriter, r *http.Request) {
	if !catalogOn || catalogDB == nil {
		sendErr(w, 400, "catalog disabled")
		return
	}
	full := queryParam(r, "full", "") == "1"
	onlyLib := strings.TrimSpace(queryParam(r, "lib", ""))
	itemID := strings.TrimSpace(queryParam(r, "item", ""))
	if itemID != "" {
		ok := catalogRescanItem(itemID)
		sendJSON(w, 200, map[string]any{"ok": ok, "item": itemID})
		return
	}
	go func() {
		for _, l := range getLibraries() {
			if onlyLib != "" && l.Name != onlyLib {
				continue
			}
			if onlyLib != "" || l.Source != "emby" || full {
				catalogScanLibrary(l, true, false)
			}
		}
		catalogRecomputeStats()
		log.Printf("[catalog] manual rescan done")
	}()
	sendJSON(w, 200, map[string]any{"ok": true, "full": full, "lib": onlyLib})
}

func handleCatalogItems(w http.ResponseWriter, r *http.Request) {
	if catalogDB == nil {
		sendErr(w, 503, "catalog not ready")
		return
	}
	lib := strings.TrimSpace(queryParam(r, "lib", ""))
	f := queryParam(r, "filter", "all")
	if _, ok := embyFilters[f]; !ok {
		f = "all"
	}
	term := strings.TrimSpace(queryParam(r, "q", ""))
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 24, 1, 60)
	sendJSON(w, 200, catalogItems(lib, f, term, page, size))
}

func handleNotifications(w http.ResponseWriter, r *http.Request) {
	if catalogDB == nil {
		sendJSON(w, 200, map[string]any{"items": []any{}, "unread": 0})
		return
	}
	if r.Method == http.MethodPost {
		_, _ = catalogDB.Exec("update notification set read=1 where read=0")
		sendJSON(w, 200, map[string]any{"ok": true})
		return
	}
	rows := catalogQueryMaps("select id,item_id,public_id,title,lib,num,poster,created_at,read from notification order by id desc limit 30")
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		items = append(items, map[string]any{
			"id": intval(x["id"]), "item_id": str(x["public_id"]), "title": str(x["title"]), "lib": str(x["lib"]),
			"num": str(x["num"]), "poster": str(x["poster"]), "created_at": intval(x["created_at"]), "read": intval(x["read"]) > 0,
		})
	}
	var unread int64
	_ = catalogDB.QueryRow("select count(*) from notification where read=0").Scan(&unread)
	sendJSON(w, 200, map[string]any{"items": items, "unread": unread})
}

func handleCatalogSubtitle(w http.ResponseWriter, r *http.Request) {
	if catalogDB == nil {
		http.Error(w, "not found", 404)
		return
	}
	pub := queryParam(r, "id", "")
	file := filepath.Base(queryParam(r, "file", ""))
	if pub == "" || file == "" || !isSubtitleFile(file) {
		sendErr(w, 400, "bad subtitle")
		return
	}
	fid, _ := strconv.ParseInt(queryParam(r, "fid", "0"), 10, 64)
	var rows []map[string]any
	if fid > 0 {
		rows = catalogQueryMaps(`select m.host_path from subtitle s join media_file m on m.id=s.media_file_id
			join item i on i.id=m.item_id where i.public_id=? and m.id=? and s.rel_path=? limit 1`, pub, fid, file)
	} else {
		rows = catalogQueryMaps(`select m.host_path from subtitle s join media_file m on m.id=s.media_file_id
			join item i on i.id=m.item_id where i.public_id=? and s.rel_path=? limit 1`, pub, file)
	}
	if len(rows) == 0 {
		http.Error(w, "not found", 404)
		return
	}
	sp := filepath.Join(filepath.Dir(str(rows[0]["host_path"])), file)
	b, err := subtitleToVTT(sp)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

func catalogClearHomeCache() {
	homeCacheMu.Lock()
	homeCacheMap = map[string]homeCacheEntry{}
	homeCacheMu.Unlock()
}

func catFirst(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// ---------------- 独立平台辅助 ----------------

func catalogPickFile(files []map[string]any, ver string) map[string]any {
	if len(files) == 0 {
		return nil
	}
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return files[0]
	}
	want := filepath.ToSlash(ver)
	for _, f := range files {
		if filepath.ToSlash(str(f["rel_path"])) == want {
			return f
		}
	}
	for _, f := range files {
		if filepath.ToSlash(str(f["host_path"])) == want {
			return f
		}
	}
	// 兼容只传文件名（basename）的旧调用：只有唯一匹配时才采用，避免跨季同名误选。
	wb := filepath.Base(ver)
	var found map[string]any
	n := 0
	for _, f := range files {
		if filepath.Base(filepath.ToSlash(str(f["rel_path"]))) == wb {
			found = f
			n++
		}
	}
	if n == 1 {
		return found
	}
	return files[0]
}

func catalogHostFile(pub, ver string) string {
	it := catalogItemByPublic(pub)
	if it == nil {
		return ""
	}
	files := catalogQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", intval(it["id"]))
	if len(files) == 0 {
		return ""
	}
	if f := catalogPickFile(files, ver); f != nil {
		return str(f["host_path"])
	}
	return ""
}

func catalogPlaylist(pub string, limit int) map[string]any {
	it := catalogItemByPublic(pub)
	if it == nil {
		return nil
	}
	name := str(it["title"])
	re := regexp.MustCompile(`^([A-Za-z0-9]+)-`)
	rows := []map[string]any{}
	if m := re.FindStringSubmatch(name); len(m) > 1 {
		pre := m[1] + "-"
		rows = catalogQueryMaps(`select public_id as id, title as name from item
			where library_id=? and deleted_at=0 and title like ? order by title limit 300`,
			intval(it["library_id"]), pre+"%")
	}
	if len(rows) <= 1 {
		return map[string]any{"items": []map[string]any{{"id": pub, "name": name}}, "index": 0, "sid": ""}
	}
	pos := -1
	for i, x := range rows {
		if str(x["id"]) == pub {
			pos = i
			break
		}
	}
	start := 0
	if pos >= 0 {
		start = pos - limit/3
		if start < 0 {
			start = 0
		}
		if start+limit > len(rows) {
			start = len(rows) - limit
			if start < 0 {
				start = 0
			}
		}
	}
	items := []map[string]any{}
	idx := 0
	for i := start; i < len(rows) && len(items) < limit; i++ {
		it := map[string]any{"id": str(rows[i]["id"]), "name": str(rows[i]["name"])}
		if it["id"] == pub {
			idx = len(items)
		}
		items = append(items, it)
	}
	return map[string]any{"items": items, "index": idx, "sid": ""}
}

func catalogShotFiles(pub string) []string {
	it := catalogItemByPublic(pub)
	if it == nil {
		return nil
	}
	files := catalogQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", intval(it["id"]))
	if len(files) == 0 {
		return nil
	}
	folder := filepath.Dir(str(files[0]["host_path"]))
	ents, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	names := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		lf := strings.ToLower(e.Name())
		if !(strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")) {
			continue
		}
		for _, k := range []string{"fanart", "backdrop", "thumb", "shot", "still", "scene", "screenshot"} {
			if strings.Contains(lf, k) {
				names = append(names, filepath.Join(folder, e.Name()))
				break
			}
		}
	}
	sort.Strings(names)
	return names
}

func catalogRecomputeEpisodeItemPlayed(itemID, now int64) {
	var total, playedCnt int64
	_ = catalogDB.QueryRow("select count(*) from media_file where item_id=?", itemID).Scan(&total)
	_ = catalogDB.QueryRow("select count(*) from media_user where item_id=? and user_key='default' and played=1", itemID).Scan(&playedCnt)
	if total > 0 && playedCnt >= total {
		_, _ = catalogDB.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?, 'default', 0, 1, ?)
			on conflict(item_id,user_key) do update set played=1`, itemID, now)
	} else {
		_, _ = catalogDB.Exec("update item_user set played=0 where item_id=? and user_key='default' and played=1", itemID)
	}
}

func catalogProgressSave(pub, ver string, ticks, durTicks int64, stopped bool) bool {
	it := catalogItemByPublic(pub)
	if it == nil {
		return false
	}
	itemID := intval(it["id"])
	files := catalogQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	if len(files) == 0 {
		return false
	}
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	fid := intval(files[0]["id"])
	if ver != "" {
		for _, f := range files {
			if filepath.Base(str(f["host_path"])) == filepath.Base(ver) {
				fid = intval(f["id"])
				break
			}
		}
	}
	ms := ticks / 10000
	durMs := durTicks / 10000
	finished := stopped
	if durMs > 0 {
		if ms >= durMs*95/100 {
			finished = true
		}
		if durMs > 20*60*1000 && durMs-ms <= 60000 && ms >= durMs/2 {
			finished = true
		}
	}
	if stopped {
		ms = 0
	}
	event := "progress"
	if finished {
		event = "stop"
	}
	now := time.Now().Unix()
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	if ms <= 0 || finished {
		if finished {
			if episodeMode {
				_, _ = catalogDB.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key='default'", itemID, fid)
			} else {
				_, _ = catalogDB.Exec("delete from play_progress where item_id=? and user_key='default'", itemID)
			}
		} else {
			_, _ = catalogDB.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key='default'", itemID, fid)
		}
	} else {
		_, _ = catalogDB.Exec(`insert into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at)
			values(?,?, 'default', ?, ?, ?)
			on conflict(item_id,media_file_id,user_key) do update set position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,updated_at=excluded.updated_at`,
			itemID, fid, ms, durMs, now)
	}
	if ticks > 0 {
		_, _ = catalogDB.Exec(`insert into play_history(item_id,media_file_id,user_key,position_ms,last_event,play_count,last_played_at)
			values(?,?,'default',?,?,1,?)
			on conflict(item_id,media_file_id,user_key) do update set
				position_ms=excluded.position_ms,
				last_event=excluded.last_event,
				last_played_at=excluded.last_played_at,
				play_count=play_history.play_count + case when play_history.last_event='stop' and excluded.last_event!='stop' then 1 else 0 end`,
			itemID, fid, ms, event, now)
	}
	if episodeMode {
		if finished {
			_, _ = catalogDB.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?, 'default', 0, 1, ?)
				on conflict(item_id,media_file_id,user_key) do update set played=1, updated_at=excluded.updated_at`, itemID, fid, now)
		} else if ms > 0 {
			_, _ = catalogDB.Exec("update media_user set played=0 where item_id=? and media_file_id=? and user_key='default' and played=1", itemID, fid)
		}
		catalogRecomputeEpisodeItemPlayed(itemID, now)
	} else {
		if finished {
			_, _ = catalogDB.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?, 'default', 0, 1, ?)
				on conflict(item_id,user_key) do update set played=1`, itemID, now)
		} else if ms > 0 {
			_, _ = catalogDB.Exec("update item_user set played=0 where item_id=? and user_key='default' and played=1", itemID)
		}
	}
	homeCacheInvalidatePrefix("continue:")
	return true
}

func catalogPlayHistory(limit int) map[string]any {
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows := catalogQueryMaps(`select h.item_id, h.media_file_id, h.position_ms, h.last_event, h.play_count, h.last_played_at,
		i.public_id, i.title, i.num, l.name as lib,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from play_history h
		join item i on i.id=h.item_id
		join library l on l.id=i.library_id
		where h.user_key='default' and i.deleted_at=0 and l.enabled=1
		order by h.last_played_at desc limit ?`, limit)
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		pub := str(r["public_id"])
		items = append(items, map[string]any{
			"id":             pub,
			"name":           str(r["title"]),
			"num":            str(r["num"]),
			"lib":            str(r["lib"]),
			"poster":         "/api/emby/image?id=" + pub + "&kind=poster",
			"position_ms":    intval(r["position_ms"]),
			"last_event":     str(r["last_event"]),
			"play_count":     intval(r["play_count"]),
			"last_played_at": intval(r["last_played_at"]),
			"path":           str(r["host_path"]),
		})
	}
	total := 0
	if q := catalogQueryMaps("select count(*) as n, coalesce(sum(h.play_count),0) as plays from play_history h join item i on i.id=h.item_id join library l on l.id=i.library_id where h.user_key='default' and i.deleted_at=0 and l.enabled=1"); len(q) > 0 {
		total = int(intval(q[0]["n"]))
	}
	today := 0
	dayStart := time.Now().Truncate(24 * time.Hour).Unix()
	if q := catalogQueryMaps("select count(*) as n from play_history h join item i on i.id=h.item_id join library l on l.id=i.library_id where h.user_key='default' and i.deleted_at=0 and l.enabled=1 and h.last_played_at>=?", dayStart); len(q) > 0 {
		today = int(intval(q[0]["n"]))
	}
	return map[string]any{"items": items, "total": total, "today": today}
}

func handlePlayHistory(w http.ResponseWriter, r *http.Request) {
	if !catalogUsableNow() {
		sendJSON(w, 200, map[string]any{"items": []any{}, "total": 0, "today": 0})
		return
	}
	limit, _ := strconv.Atoi(queryParam(r, "limit", "50"))
	sendJSON(w, 200, catalogPlayHistory(limit))
}

func catalogAction(pub, act string, fileID int64) bool {
	it := catalogItemByPublic(pub)
	if it == nil {
		return false
	}
	itemID := intval(it["id"])
	files := catalogQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	fav, played := -1, -1
	switch act {
	case "favorite":
		fav = 1
	case "unfavorite":
		fav = 0
	case "played":
		played = 1
	case "unplayed":
		played = 0
	default:
		return false
	}
	now := time.Now().Unix()
	catalogWriteMu.Lock()
	defer catalogWriteMu.Unlock()
	if fileID > 0 {
		found := false
		for _, f := range files {
			if intval(f["id"]) == fileID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		_, _ = catalogDB.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?, 'default', ?, ?, ?)
			on conflict(item_id,media_file_id,user_key) do update set favorite=case when ?>=0 then ? else favorite end,
			played=case when ?>=0 then ? else played end, updated_at=excluded.updated_at`,
			itemID, fileID, maxInt(fav, 0), maxInt(played, 0), now, fav, fav, played, played)
		if act == "played" {
			_, _ = catalogDB.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key='default'", itemID, fileID)
			homeCacheInvalidatePrefix("continue:")
		}
		if episodeMode && (act == "played" || act == "unplayed") {
			catalogRecomputeEpisodeItemPlayed(itemID, now)
		}
		return true
	}
	_, _ = catalogDB.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?, 'default', ?, ?, ?)
		on conflict(item_id,user_key) do update set favorite=case when ?>=0 then ? else favorite end,
		played=case when ?>=0 then ? else played end, updated_at=excluded.updated_at`,
		itemID, maxInt(fav, 0), maxInt(played, 0), now, fav, fav, played, played)
	if episodeMode && (act == "played" || act == "unplayed") {
		for _, f := range files {
			fid := intval(f["id"])
			_, _ = catalogDB.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?, 'default', 0, ?, ?)
				on conflict(item_id,media_file_id,user_key) do update set played=excluded.played, updated_at=excluded.updated_at`,
				itemID, fid, maxInt(played, 0), now)
		}
	}
	if act == "played" {
		_, _ = catalogDB.Exec("delete from play_progress where item_id=? and user_key='default'", itemID)
		homeCacheInvalidatePrefix("continue:")
	}
	return true
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

package server

import (
	"database/sql"
	"fmt"
	"mma/internal/access"
	"net/http"
	"sync"
	"sync/atomic"

	"mma/internal/admin"
	"mma/internal/auth"
	"mma/internal/emby"
	"mma/internal/folder"
	"mma/internal/gaps"
	"mma/internal/hls"
	"mma/internal/libcfg"
	"mma/internal/store"
	"mma/internal/webhook"

	"mma/internal/config"
	_ "modernc.org/sqlite"
)

var (
	statusText   = map[int]string{-2: "已终止", -1: "失败", 0: "等待中", 1: "处理中", 2: "已完成", 3: "整理等待", 4: "整理中", 5: "已跳过"}
	statusGroups = map[string][]int{
		"waiting":    {0, 3},
		"processing": {1, 4},
		"done":       {2},
		"failed":     {-1},
		"aborted":    {-2},
		"skipped":    {5},
	}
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
	missingKeys   = []string{"invalid", "no_poster", "no_meta", "error"}
	embyFilters   = emby.Filters
	videoExt      = []string{".strm", ".mp4", ".mkv", ".avi", ".wmv", ".mov", ".ts", ".m2ts", ".flv", ".rmvb"}
	mdcOnlyRoutes = map[string]bool{
		"/api/stats": true, "/api/tasks": true, "/api/ids": true, "/api/overview": true,
		"/api/actresses": true, "/api/logs": true, "/api/avatar": true, "/api/mdc/task": true,
	}
)

// Features is the runtime feature-detection state (MDC integration).
type Features struct {
	Mdc      bool
	Source   string
	Detected map[string]bool
	Reason   string
}

// serverCaches groups all response/data caches by domain so Server stays a
// small composition root instead of a flat bag of cache fields.
type serverCaches struct {
	statsC statsCache

	homeC homeCache

	itemsC itemsCache

	embyCache embyListCache

	embySess embySessionStore

	verC  versionCache
	scanC scanCache

	mdcDirs  mdcDirsCache
	mdcItemC mdcItemCache
	embyOV   overviewCache

	cdnC cdnCache

	// strmIdxC caches strm URL -> library name lookups (rebuilt every 60s).
	strmIdxC    access.StrmIndexCache
	folderStrmC access.FolderStrmCache

	diskC diskCache

	westernC westernCache
}

// serverClients groups outbound HTTP clients.
type serverClients struct {
	apiClient     *http.Client
	rawClient     *http.Client
	mediaClient   *http.Client
	webhookClient *http.Client
}

// authRuntime groups authentication/session runtime state.
type authRuntime struct {
	loginLimit auth.Limiter

	authMu       sync.Mutex
	authSessions map[string]int64
	authOnce     sync.Once
	auth         *authStore

	sessionSeenMu sync.Mutex
	sessionSeen   map[string]int64
}

// webhookRing holds the in-memory webhook event ring (delivery engine lives in
// internal/webhook).
type webhookRing struct {
	whMu     sync.Mutex
	whRecent []webhookEvent
	whSeen   map[string]int64
}

// Server holds all state and implements the HTTP API.
type Server struct {
	cfg      Config
	cfgMu    sync.RWMutex
	cfgStore *config.Store
	// cacheGen is the unified generation for catalog-derived response caches.
	// Any catalog or home-visible mutation bumps it; caches include it in their
	// key so stale entries become unreachable immediately.
	cacheGen atomic.Uint64
	prog     *progressStore
	metrics  serverMetrics

	gaps    *gaps.Service
	folder  *folder.Service
	libcfg  *libcfg.Service
	libOnce sync.Once
	admin   *admin.Handler

	// userWriteMu serializes writes to user data (state db) across handlers.
	userWriteMu sync.Mutex

	// allowLoopbackProxy is only set by tests (fake upstream on 127.0.0.1).
	allowLoopbackProxy bool

	authRuntime
	serverCaches
	serverClients
	webhookRing

	featMu sync.RWMutex
	feat   Features

	dbMu sync.Mutex
	dbs  map[string]*sql.DB

	embyLogMu sync.Mutex

	embyCredsCache *emby.Creds

	// transcodeSem bounds concurrent ffmpeg processes (transcode + HLS).
	transcodeMu  sync.Mutex
	transcodeSem chan struct{}

	// shotGenSem bounds background still-frame extraction for detail shots.
	shotGenMu  sync.Mutex
	shotGenSem chan struct{}

	wh *webhook.Service

	mdcWatchOnce sync.Once
	mdcWatchMu   sync.Mutex
	mdcWatchStop chan struct{}

	hls     *hls.Manager
	hlsOnce sync.Once

	events *eventHub

	catOnce sync.Once
	cat     *Catalog
}

// New builds a Server from cfg.
// cfgSnap returns a consistent copy of the runtime config. System settings
// updates replace fields under cfgMu; readers take this snapshot instead of
// touching s.cfg directly.
func (s *Server) bumpCacheGeneration() { s.cacheGen.Add(1) }

func (s *Server) cacheGeneration() uint64 { return s.cacheGen.Load() }

func (s *Server) cfgSnap() Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func New(cfg Config) *Server {
	setupLogging()
	s := &Server{
		cfg:         cfg,
		cfgStore:    config.NewStore(cfg.ConfigFile),
		prog:        &progressStore{path: cfg.ProgressFile},
		metrics:     newServerMetrics(),
		feat:        Features{Source: "auto", Detected: map[string]bool{}},
		dbs:         map[string]*sql.DB{},
		authRuntime: authRuntime{authSessions: map[string]int64{}},
		events:      newEventHub(),
	}
	s.initHTTPClients()
	s.wh = webhook.NewService(webhook.Deps{
		Config:       s.webhookConfig,
		AllowPrivate: func(host string) bool { return s.cfgSnap().ProxyAllow[host] },
		Client:       s.webhookClient,
		Record:       s.webhookRecord,
	})
	s.gaps = gaps.NewService(gaps.Deps{
		CatDB: func() *sql.DB {
			c := s.catUsable()
			if c == nil {
				return nil
			}
			return c.db
		},
		CatalogItemMap: func(m map[string]any) map[string]any {
			c := s.catUsable()
			if c == nil {
				return m
			}
			return c.catalogItemMap(m)
		},
		MdcEnabled:       s.mdcEnabled,
		MdcDB:            s.mdcDB,
		MdcTaskIDForItem: s.mdcTaskIDForItem,
		MdcCall:          s.mdcCall,
		FileExists:       store.FileExists,
		EpisodeFill:      s.episodeFillForBatch,
		ItemScrape:       s.itemScrapeForBatch,
		WesternSync:      s.gapSyncWesternTables,
		WesternStats:     s.westernGapStats,
	})
	s.folder = folder.NewService(folder.Deps{
		Libraries:       s.getLibraries,
		ResolveHostPath: s.resolveHostPath,
		Progress:        s.prog.get,
		EmbyMediaHost:   func() string { return s.cfgSnap().EmbyMediaHost },
	})
	s.ensureAuthStore()
	s.startMdcTaskWatch()
	// Legacy catalogs may still have media_file.strm_url empty; fill it once in
	// the background so hot-path lookups stay index-only.
	go s.backfillStrmURLs()
	return s
}

// ---- SQLite (read-only pools) ----

func (s *Server) openRO(path string) (*sql.DB, error) {
	if !store.FileExists(path) {
		return nil, fmt.Errorf("sqlite: database file not found: %s", path)
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if db, ok := s.dbs[path]; ok {
		return db, nil
	}
	db, err := store.OpenRO(path)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	s.dbs[path] = db
	return db, nil
}

func (s *Server) closeDBs() {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	for p, db := range s.dbs {
		db.Close()
		delete(s.dbs, p)
	}
}

func (s *Server) mdcDB() (*sql.DB, error) { return s.openRO(s.cfgSnap().MdcDB) }

func (s *Server) embyDB() (*sql.DB, error) {
	if !store.FileExists(s.cfgSnap().EmbyDB) {
		return nil, fmt.Errorf("未配置 Emby 数据库（library.db）：%s", s.cfgSnap().EmbyDB)
	}
	return s.openRO(s.cfgSnap().EmbyDB)
}

func (s *Server) embyDBOk() bool { return store.FileExists(s.cfgSnap().EmbyDB) }

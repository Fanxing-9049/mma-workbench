package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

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
	missingKeys = []string{"invalid", "no_poster", "no_meta", "error"}
	embyFilters = map[string]string{
		"any":      "(Overview is null or Overview = '' or Images is null or Images = '' or Images not like '%Primary%')",
		"overview": "(Overview is null or Overview = '')",
		"poster":   "(Images is null or Images = '' or Images not like '%Primary%')",
		"all":      "1=1",
	}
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

// Server holds all state and implements the HTTP API.
type Server struct {
	cfg      Config
	cfgStore *configStore
	prog     *progressStore

	gap gapStore

	// userWriteMu serializes writes to user data (state db) across handlers.
	userWriteMu sync.Mutex

	// allowLoopbackProxy is only set by tests (fake upstream on 127.0.0.1).
	allowLoopbackProxy bool

	loginMu    sync.Mutex
	loginFails map[string]*loginAttempt

	sessionSeenMu sync.Mutex
	sessionSeen   map[string]int64

	featMu sync.RWMutex
	feat   Features

	dbMu sync.Mutex
	dbs  map[string]*sql.DB

	embyLogMu sync.Mutex

	statsMu  sync.Mutex
	statsVal *Stats
	statsAt  time.Time

	embyTokenMu  sync.Mutex
	embyTokenV   string
	embyTokenAt  time.Time
	embyTokenSet bool

	embyUpMu  sync.Mutex
	embyUpV   bool
	embyUpAt  time.Time
	embyUpSet bool

	embySIDMu  sync.Mutex
	embySIDV   string
	embySIDAt  time.Time
	embySIDSet bool

	embyUIDMu sync.Mutex
	embyUIDV  string

	embyUTokMu  sync.Mutex
	embyUTokV   string
	embyUTokAt  time.Time
	embyUTokSet bool

	homeLatestMu sync.Mutex
	homeLatestV  *homeLatestCache

	homeLibMu sync.Mutex
	homeLib   map[string]*homeLibCache

	homeMdcMu sync.Mutex
	homeMdcV  *homeMdcCache

	itemsMu sync.Mutex
	items   map[string]*itemsCacheEntry

	embyCacheMu  sync.Mutex
	embyCache    map[string]*embyListCacheEntry
	libTypes     map[string]string
	libTypesAt   time.Time
	embyInflight map[string]chan struct{}

	embySessMu sync.Mutex
	embySess   map[string]*embyClientSession

	verMu  sync.Mutex
	verMap map[string]*verCacheEntry
	verSeq int64

	libScanMu sync.Mutex
	libScan   map[string]*scanEntry

	mdcDirsMu  sync.Mutex
	mdcDirsV   map[string][]any
	mdcDirsAt  time.Time
	mdcDirsSet bool

	mdcItemMu       sync.Mutex
	mdcItemV        *mdcItemIndex
	mdcItemAt       time.Time
	mdcItemBuilding bool

	embyOVMu  sync.Mutex
	embyOVV   *embyOverviewCache
	embyOVAt  time.Time
	embyOVSet bool

	cdnMu  sync.Mutex
	cdnLoc map[string]*cdnEntry

	// strmIndex caches strm URL -> library name lookups (rebuilt every 60s).
	strmIdxMu       sync.Mutex
	strmIdx         map[string]string
	strmIdxAt       time.Time
	strmBackfilling bool
	folderStrmMu    sync.Mutex
	folderStrmSet   map[string]bool
	folderStrmAt    time.Time

	// transcodeSem bounds concurrent ffmpeg processes (transcode + HLS).
	transcodeMu  sync.Mutex
	transcodeSem chan struct{}

	// webhook worker state (see webhook.go).
	webhookOnce sync.Once
	webhookQ    chan webhookEvent
	whSem       chan struct{}
	whStop      chan struct{}
	whMu        sync.Mutex
	whRecent    []webhookEvent
	whDedupe    map[string]int64
	whSeen      map[string]int64

	diskMu    sync.Mutex
	diskCache []map[string]any
	diskAt    time.Time
	diskTTL   time.Duration

	mdcWatchOnce sync.Once
	mdcWatchMu   sync.Mutex
	mdcWatchStop chan struct{}

	hlsMu       sync.Mutex
	hlsSessions map[string]*hlsSession

	apiClient *http.Client
	rawClient *http.Client

	authMu       sync.Mutex
	authSessions map[string]int64
	authOnce     sync.Once
	auth         *authStore

	events *eventHub

	catOnce sync.Once
	cat     *Catalog
}

// New builds a Server from cfg.
func New(cfg Config) *Server {
	setupLogging()
	s := &Server{
		cfg:          cfg,
		cfgStore:     &configStore{path: cfg.ConfigFile},
		prog:         &progressStore{path: cfg.ProgressFile},
		feat:         Features{Source: "auto", Detected: map[string]bool{}},
		dbs:          map[string]*sql.DB{},
		homeLib:      map[string]*homeLibCache{},
		items:        map[string]*itemsCacheEntry{},
		verMap:       map[string]*verCacheEntry{},
		libScan:      map[string]*scanEntry{},
		cdnLoc:       map[string]*cdnEntry{},
		authSessions: map[string]int64{},
		events:       newEventHub(),
	}
	s.initHTTPClients()
	s.ensureAuthStore()
	s.startMdcTaskWatch()
	return s
}

// ---- SQLite (read-only pools) ----

func (s *Server) openRO(path string) (*sql.DB, error) {
	if !fileExists(path) {
		return nil, fmt.Errorf("sqlite: database file not found: %s", path)
	}
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	if db, ok := s.dbs[path]; ok {
		return db, nil
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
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

func (s *Server) mdcDB() (*sql.DB, error) { return s.openRO(s.cfg.MdcDB) }

func (s *Server) embyDB() (*sql.DB, error) {
	if !fileExists(s.cfg.EmbyDB) {
		return nil, fmt.Errorf("未配置 Emby 数据库（library.db）：%s", s.cfg.EmbyDB)
	}
	return s.openRO(s.cfg.EmbyDB)
}

func (s *Server) embyDBOk() bool { return fileExists(s.cfg.EmbyDB) }

// queryMaps runs a query and returns rows as column->value maps ([]byte converted to string).
func queryMaps(db *sql.DB, q string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			switch v := vals[i].(type) {
			case []byte:
				m[c] = string(v)
			default:
				m[c] = v
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func mapStr(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	}
	return fmt.Sprint(v)
}

func mapInt64(m map[string]any, k string) (int64, bool) {
	v, ok := m[k]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case int64:
		return t, true
	case float64:
		return int64(t), true
	case int:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	}
	return 0, false
}

func jsonObj(s string) map[string]any {
	if s == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// pyDirname / pyBasename mirror os.path.dirname / os.path.basename ("" stays "").
func pyDirname(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Dir(p)
}

func pyBasename(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

func orEmpty(v any) string {
	if !pyTruthy(v) {
		return ""
	}
	return pyStr(v)
}

func boolOf(v any) bool { return pyTruthy(v) }

// rowToItem converts a task row to the JSON item shape consumed by mma.html.
func (s *Server) rowToItem(r map[string]any) map[string]any {
	get := func(k string) string { return mapStr(r, k) }
	ir := jsonObj(get("image_result"))
	pr := jsonObj(get("parse_result"))
	md := jsonObj(get("metadata"))
	em := asMap(pr["extra_meta"])
	if em == nil {
		em = map[string]any{}
	}
	target := get("target_path")
	if target == "" {
		target = get("source_path")
	}
	started := get("started_at")
	if started == "" {
		started = get("created_at")
	}
	var duration any
	if a, ok := parseISOTime(started); ok {
		if b, ok2 := parseISOTime(get("end_at")); ok2 {
			d := math.Round(b.Sub(a).Seconds()*100) / 100
			duration = d
		}
	}
	poster := orEmpty(ir["poster"])
	scrape := get("target_path")
	if scrape == "" {
		scrape = get("target_dir")
	}
	statusVal := r["status"]
	statusTextVal := ""
	statusNum := -9999
	if n, ok := mapInt64(r, "status"); ok {
		statusNum = int(n)
		if t, ok := statusText[statusNum]; ok {
			statusTextVal = t
		} else {
			statusTextVal = strconv.Itoa(statusNum)
		}
	} else {
		statusTextVal = "None"
	}
	trigNum, _ := mapInt64(r, "trigger")
	trigTxt, ok := triggerText[int(trigNum)]
	if !ok {
		trigTxt = mapStr(r, "trigger")
	}
	linkNum, _ := mapInt64(r, "link_mode")
	linkTxt, ok := linkText[int(linkNum)]
	if !ok {
		linkTxt = mapStr(r, "link_mode")
	}
	var titleVal any = r["title"]
	if !pyTruthy(titleVal) {
		titleVal = md["Title"]
	}
	if titleVal == nil {
		titleVal = ""
	}
	var seriesVal any = md["Series"]
	if seriesVal == nil {
		seriesVal = ""
	}
	part := em["part"]
	if part == nil {
		part = ""
	}
	b := func(k string) bool { v, _ := em[k].(bool); return v }
	res := strings.TrimLeft(orEmpty(em["resolution"]), "_")
	return map[string]any{
		"id":         r["id"],
		"number":     get("number"),
		"title":      titleVal,
		"actors":     get("actors"),
		"series":     seriesVal,
		"poster":     poster,
		"dir":        slashDir(target),
		"file":       slashBase(target),
		"watch_dir":  slashDir(get("source_path")),
		"scrape_dir": slashDir(scrape),
		"strm_dir":   slashDir(poster),
		"version": map[string]any{
			"resolution": res,
			"uncensored": b("is_uncensored"),
			"leak":       b("is_uncensored_leak"),
			"hack":       b("is_uncensored_hack"),
			"censored":   b("is_censored"),
			"ltx":        b("is_ltx"),
			"subtitle":   b("has_subtitle"),
			"part":       part,
		},
		"status":       statusVal,
		"status_text":  statusTextVal,
		"trigger_text": trigTxt,
		"link_text":    linkTxt,
		"subtitle":     b("has_subtitle"),
		"ltx":          b("is_ltx"),
		"category":     catText(pr["category"]),
		"error":        get("error_message"),
		"duration":     duration,
		"created_at":   get("created_at"),
		"started_at":   get("started_at"),
		"end_at":       get("end_at"),
	}
}

func catText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		for k, vv := range t {
			if sub, ok := vv.(map[string]any); ok {
				if s := catText(sub); s != "" {
					return k + "/" + s
				}
				return k
			}
			if vv != nil {
				return pyStr(vv)
			}
			return k
		}
	}
	return ""
}

// ---- progress.json ----

type progressStore struct {
	mu   sync.Mutex
	path string
}

func (p *progressStore) loadLocked() map[string]any {
	b, err := os.ReadFile(p.path)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func progKey(iid, ver string) string {
	if ver != "" {
		return iid + "|" + ver
	}
	return iid
}

func (p *progressStore) get(iid, ver string) int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.loadLocked()
	v, ok := d[progKey(iid, ver)]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	return 0
}

func (p *progressStore) set(iid, ver string, ticks int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.loadLocked()
	k := progKey(iid, ver)
	if ticks > 0 {
		d[k] = ticks
	} else {
		delete(d, k)
	}
	if len(d) > 3000 {
		n := 0
		for kk := range d {
			delete(d, kk)
			n++
			if n >= 500 {
				break
			}
		}
	}
	if dir := filepath.Dir(p.path); dir != "" && dir != "." {
		os.MkdirAll(dir, 0o755)
	}
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	tmp := p.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	os.Rename(tmp, p.path)
}

// ---- stats ----

// Stats is the payload of /api/stats.
type Stats struct {
	Total   int64            `json:"total"`
	Status  map[string]int64 `json:"status"`
	Missing map[string]int64 `json:"missing"`
	Today   map[string]int64 `json:"today"`
}

func emptyStats() *Stats {
	return &Stats{Status: map[string]int64{}, Missing: map[string]int64{}, Today: map[string]int64{}}
}

func (s *Server) mdcEnabled() bool {
	s.featMu.RLock()
	defer s.featMu.RUnlock()
	return s.feat.Mdc
}

func (s *Server) featuresSnapshot() Features {
	s.featMu.RLock()
	defer s.featMu.RUnlock()
	f := s.feat
	det := make(map[string]bool, len(f.Detected))
	for k, v := range f.Detected {
		det[k] = v
	}
	f.Detected = det
	return f
}

func (s *Server) setFeatures(f Features) {
	s.featMu.Lock()
	defer s.featMu.Unlock()
	s.feat = f
}

// computeStats mirrors compute_stats() in mma_server.py.
func (s *Server) computeStats() *Stats {
	out := emptyStats()
	if !s.mdcEnabled() {
		return out
	}
	db, err := s.mdcDB()
	if err != nil {
		return out
	}
	byStatus := map[int]int64{}
	rows, err := db.Query("select status, count(*) from task group by status")
	if err == nil {
		for rows.Next() {
			var st sql.NullInt64
			var n int64
			if rows.Scan(&st, &n) == nil && st.Valid {
				byStatus[int(st.Int64)] = n
			}
		}
		rows.Close()
	}
	for g, ss := range statusGroups {
		var sum int64
		for _, st := range ss {
			sum += byStatus[st]
		}
		out.Status[g] = sum
	}
	sel := []string{"count(*)"}
	for _, k := range missingKeys {
		sel = append(sel, fmt.Sprintf("sum(case when %s then 1 else 0 end)", taskFilters[k]))
	}
	vals := make([]sql.NullInt64, len(sel))
	ptrs := make([]any, len(sel))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := db.QueryRow("select " + strings.Join(sel, ", ") + " from task").Scan(ptrs...); err == nil {
		out.Total = vals[0].Int64
		for i, k := range missingKeys {
			out.Missing[k] = vals[i+1].Int64
		}
	}
	today := time.Now().Format("2006-01-02")
	var tt, td, tf sql.NullInt64
	db.QueryRow("select count(*), sum(case when status=2 then 1 else 0 end), sum(case when status=-1 then 1 else 0 end) "+
		"from task where substr(coalesce(started_at, created_at),1,10) = ?", today).Scan(&tt, &td, &tf)
	out.Today["total"] = tt.Int64
	out.Today["done"] = td.Int64
	out.Today["failed"] = tf.Int64
	return out
}

func (s *Server) getStats() *Stats {
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	if s.statsVal == nil || time.Since(s.statsAt) > 60*time.Second {
		s.statsVal = s.computeStats()
		s.statsAt = time.Now()
	}
	return s.statsVal
}

func (s *Server) invalidateStats() {
	s.statsMu.Lock()
	s.statsAt = time.Time{}
	s.statsMu.Unlock()
}

// statsRefresher runs in the background, refreshing stats every 60s when MDC is enabled.
func (s *Server) statsRefresher(stop <-chan struct{}) {
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if s.mdcEnabled() {
				v := s.computeStats()
				s.statsMu.Lock()
				s.statsVal = v
				s.statsAt = time.Now()
				s.statsMu.Unlock()
			}
		}
	}
}

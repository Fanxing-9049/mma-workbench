package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var Version = "1.01.15"

//go:embed admin.html
var adminHTML []byte

var (
	AppDir          string
	HTMLFile        string
	DataDir         string
	ConfigFile      string
	ProgressFile    string
	IndexDBPath     string
	CatalogDBPath   string
	DBFile          string
	MDCApi          string
	ActorPhotos     string
	ConfigJSON      string
	Port            string
	Host            string
	PathMap         [][2]string
	Disks           [][2]string
	EmbyURL         string
	EmbyDB          string
	AuthDB          string
	PSDB            string
	EmbyMediaPrefix string
	EmbyMediaHost   string
	EmbyNotifyConf  string
	ProxyAllow      map[string]bool
	PSURL           = "http://127.0.0.1:8080"
	PSConfig        = ""
)

func envOr(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}

func parseKVPairs(s, sep string) [][2]string {
	var out [][2]string
	for _, seg := range strings.Split(s, sep) {
		if i := strings.Index(seg, "="); i > 0 {
			k := strings.TrimSpace(seg[:i])
			v := strings.TrimSpace(seg[i+1:])
			if k != "" && v != "" {
				out = append(out, [2]string{k, v})
			}
		}
	}
	return out
}

func initConfig() {
	exe, _ := os.Executable()
	AppDir = envOr("MMA_APP_DIR", filepath.Dir(exe))
	if err := initAppConfig(); err != nil {
		log.Fatalf("[config] %v", err)
	}
}

func hostPath(p string) (string, bool) {
	for _, m := range PathMap {
		if strings.HasPrefix(p, m[0]) {
			return m[1] + p[len(m[0]):], true
		}
	}
	return "", false
}

func resolveHostPath(p string) string {
	if isSMBPath(p) {
		return resolveSMBPath(p)
	}
	if strings.HasPrefix(p, "/Media/") {
		return embyHost(p)
	}
	if hp, ok := hostPath(p); ok {
		return hp
	}
	return p
}

func sendJSON(w http.ResponseWriter, code int, v any) {
	b, err := marshalNoEscape(v)
	if err != nil {
		b = []byte(`{"error":"marshal failed"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(code)
	w.Write(b)
}

func marshalNoEscape(v any) ([]byte, error) {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(sb.String(), "\n")), nil
}

func sendErr(w http.ResponseWriter, code int, msg string) {
	sendJSON(w, code, map[string]any{"error": msg})
}

func queryParam(r *http.Request, k, def string) string {
	v := r.URL.Query().Get(k)
	if v == "" {
		return def
	}
	return v
}

func intParam(r *http.Request, k string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(k))
	if err != nil {
		v = def
	}
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	return v
}

var idRe = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
var tidRe = regexp.MustCompile(`^\d{1,12}$`)
var numRe = regexp.MustCompile(`^([A-Za-z0-9]+-\d+)`)

func numOf(name string) string {
	if m := numRe.FindStringSubmatch(strings.TrimSpace(name)); len(m) > 1 {
		return m[1]
	}
	return ""
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

func intval(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	}
	return 0
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func writeAtomicFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	return writeAtomicFile(path, data, 0644)
}

// ---------------- HTTP 路由 ----------------

func main() {
	flag.StringVar(&cliConfigPath, "config", "", "YAML 配置文件路径")
	flag.StringVar(&cliInitConfigPath, "init-config", "", "生成示例 YAML 配置并退出")
	flag.Parse()
	if strings.TrimSpace(cliInitConfigPath) != "" {
		if err := writeSampleConfig(cliInitConfigPath); err != nil {
			log.Fatalf("[config] %v", err)
		}
		return
	}
	initConfig()
	initAuth()
	_ = os.MkdirAll(DataDir, 0755)
	features = resolveFeatures()
	startCatalog()
	if !catalogOn {
		initLocalIndex()
		startLocalWatcher()
	}
	log.Printf("[mma-go] version=%s port=%s html=%s config=%s emby_db=%s mdc=%v", Version, Port, HTMLFile, ConfigFile, EmbyDB, features.Mdc)

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleIndex)
	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(adminHTML)
	})
	mux.HandleFunc("/manifest.webmanifest", serveAsset("manifest.webmanifest", "application/manifest+json; charset=utf-8"))
	mux.HandleFunc("/sw.js", serveAsset("sw.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("/icon-192.png", serveAsset("icon-192.png", "image/png"))
	mux.HandleFunc("/icon-512.png", serveAsset("icon-512.png", "image/png"))
	mux.HandleFunc("/apple-touch-icon.png", serveAsset("apple-touch-icon.png", "image/png"))
	mux.HandleFunc("/static/artplayer.js", serveAsset("artplayer.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("/static/dplayer.js", serveAsset("dplayer.js", "application/javascript; charset=utf-8"))

	mux.HandleFunc("/api/login", handleLogin)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/api/me", handleMe)
	mux.HandleFunc("/api/logout", handleLogout)
	mux.HandleFunc("/api/capabilities", func(w http.ResponseWriter, r *http.Request) { sendJSON(w, 200, featuresInfo()) })
	mux.HandleFunc("/api/events", handleEvents)
	mux.HandleFunc("/api/system-config", handleSystemConfig)
	mux.HandleFunc("/api/notify/test", handleNotifyTest)
	mux.HandleFunc("/api/notify/log", handleNotifyLog)
	mux.HandleFunc("/api/notify/import-emby", handleNotifyImportEmby)
	mux.HandleFunc("/api/libs/reorder", handleLibsReorder)
	mux.HandleFunc("/api/libs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			handleLibsPost(w, r)
			return
		}
		sendJSON(w, 200, map[string]any{"libraries": getLibraries()})
	})
	mux.HandleFunc("/api/fs/list", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 200, fsBrowse(queryParam(r, "root", "/")))
	})
	mux.HandleFunc("/api/lib/poster", handleLibPoster)
	mux.HandleFunc("/api/home/lib_latest", handleHomeLibLatest)
	mux.HandleFunc("/api/home/continue", handleHomeContinue)
	mux.HandleFunc("/api/play/history", handlePlayHistory)
	mux.HandleFunc("/api/favorites", handleFavorites)
	mux.HandleFunc("/api/features", handleFeaturesPost)
	mux.HandleFunc("/api/config", handleConfig)
	mux.HandleFunc("/api/disks", func(w http.ResponseWriter, r *http.Request) { sendJSON(w, 200, map[string]any{"disks": disksInfo()}) })
	mux.HandleFunc("/api/stats", handleStats)
	mux.HandleFunc("/api/tasks", handleTasks)
	mux.HandleFunc("/api/ids", handleIDs)
	mux.HandleFunc("/api/overview", handleOverview)
	mux.HandleFunc("/api/actresses", handleActresses)
	mux.HandleFunc("/api/logs", handleLogs)
	mux.HandleFunc("/api/avatar", handleAvatar)
	mux.HandleFunc("/img", handleImg)
	mux.HandleFunc("/api/home/mdc_latest", handleHomeMdcLatest)
	mux.HandleFunc("/api/home/latest", handleHomeLatest)
	mux.HandleFunc("/api/home/hero", handleHomeHero)
	mux.HandleFunc("/api/mdc/task", handleMdcTask)
	mux.HandleFunc("/api/mdc/job", handleMdcJob)
	mux.HandleFunc("/api/emby/playlist", handleEmbyPlaylist)
	mux.HandleFunc("/api/stream", handleStream)
	mux.HandleFunc("/api/transcode", handleTranscode)
	mux.HandleFunc("/api/emby/play", handleEmbyPlay)
	mux.HandleFunc("/api/emby/detail", handleEmbyDetail)
	mux.HandleFunc("/api/emby/image", handleEmbyImage)
	mux.HandleFunc("/api/emby/shots", handleEmbyShots)
	mux.HandleFunc("/api/emby/shot", handleEmbyShot)
	mux.HandleFunc("/api/emby/actor", handleEmbyActor)
	mux.HandleFunc("/api/local/stream", handleLocalStream)
	mux.HandleFunc("/api/emby/media", handleEmbyMedia)
	mux.HandleFunc("/api/emby/stream", handleEmbyStream)
	mux.HandleFunc("/api/emby/overview", handleEmbyOverview)
	mux.HandleFunc("/api/lib/play", handleLibPlay)
	mux.HandleFunc("/api/subtitle", handleSubtitle)
	mux.HandleFunc("/api/lib/detail", handleLibDetail)
	mux.HandleFunc("/api/lib/file", handleLibFile)
	mux.HandleFunc("/api/lib/items", handleLibItems)
	mux.HandleFunc("/api/emby/items", handleEmbyItems)
	mux.HandleFunc("/api/emby/poster", handleEmbyPoster)
	mux.HandleFunc("/api/action", handleAction)
	mux.HandleFunc("/api/emby/action", handleEmbyAction)
	mux.HandleFunc("/api/emby/progress", handleEmbyProgress)
	mux.HandleFunc("/api/catalog/status", handleCatalogStatus)
	mux.HandleFunc("/api/catalog/watch/status", handleCatalogWatchStatus)
	mux.HandleFunc("/api/catalog/rescan", handleCatalogRescan)
	mux.HandleFunc("/api/catalog/items", handleCatalogItems)
	mux.HandleFunc("/api/catalog/subtitle", handleCatalogSubtitle)
	mux.HandleFunc("/api/gaps/stats", handleGapStats)
	mux.HandleFunc("/api/gaps/items", handleGapItems)
	mux.HandleFunc("/api/gaps/batch/restart", handleGapBatchRestart)
	mux.HandleFunc("/api/gaps/batch/status", handleGapBatchStatus)
	mux.HandleFunc("/api/notifications", handleNotifications)

	addr := Host + ":" + Port
	log.Printf("listening on %s", addr)
	if features.Mdc {
		go func() {
			time.Sleep(2 * time.Second)
			statsRefresh(false)
		}()
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           logMiddleware(authMiddleware(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/" || r.URL.Path == "/admin" {
			if d := time.Since(start); d > 2*time.Second {
				log.Printf("%s %s %s", r.Method, r.URL.RequestURI(), d.Round(time.Millisecond))
			}
		}
	})
}

func serveAsset(name, ctype string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join(AppDir, name))
		if err != nil {
			sendErr(w, 404, "not found")
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Write(b)
	}
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		sendErr(w, 404, "not found")
		return
	}
	b, err := os.ReadFile(HTMLFile)
	if err != nil {
		sendErr(w, 500, "html not found: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Write(b)
}

// 判断某功能是否禁用（MDC 页面接口统一返回 404）
func mdcOnlyGuard(w http.ResponseWriter) bool {
	if !features.Mdc {
		sendJSON(w, 404, map[string]any{"error": "mdc disabled", "code": "mdc_disabled"})
		return true
	}
	return false
}

// 简单代理工具：POST JSON 到 MDC 后端
func mdcCall(method, path string, payload any) (int, string) {
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, MDCApi+path, body)
	if err != nil {
		return 502, `{"error":"bad mdc url"}`
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	cl := &http.Client{Timeout: 30 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		b, _ := marshalNoEscape(map[string]any{"error": "MDC 后端不可达: " + err.Error()})
		return 502, string(b)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func run(cmd string, args ...string) (string, error) {
	out, err := exec.Command(cmd, args...).CombinedOutput()
	return string(out), err
}

func urlQ(s string) string { return url.QueryEscape(s) }

var _ = sync.Mutex{}

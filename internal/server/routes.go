package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mma/internal/web"
)

var errBadMdc = errors.New("bad mdc value")

const taskCols = "id,number,title,actors,parse_result,image_result,metadata,status,trigger,link_mode," +
	"error_message,target_path,source_path,started_at,end_at,created_at"

// Handler returns the HTTP handler implementing the full MMA API.
type requestIDKey struct{}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

// requestIDFromContext returns the per-request id set by Handler.
func requestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey{}).(string); ok {
		return v
	}
	return ""
}

func (s *Server) Handler() http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := requestIDFromContext(r.Context())
		defer func() {
			if rec := recover(); rec != nil {
				warnf("panic serving %s %s rid=%s: %v", r.Method, r.URL.Path, rid, rec)
				// best effort: if headers were already sent this is a no-op.
				writeJSON(w, 500, map[string]any{"error": fmt.Sprint(rec)})
			}
		}()
		if ep, ok := normalizeEmbyPath(r.URL.Path); ok {
			rw := &embyStatusRecorder{ResponseWriter: w}
			start := time.Now()
			s.handleEmbyCompat(rw, r, ep)
			s.logEmbyAccess(r, rw.status, time.Since(start))
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			s.handleGet(w, r)
		case http.MethodPost:
			s.handlePost(w, r)
		case http.MethodPatch, http.MethodPut, http.MethodDelete:
			if strings.HasPrefix(r.URL.Path, "/api/admin/") {
				s.handleAdmin(w, r)
				return
			}
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		default:
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		}
	})
	// Security headers go on every response, including authMiddleware's own
	// 401/login-page replies that never reach the inner handler.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusCapture{ResponseWriter: w, status: http.StatusOK}
		w = sw
		rid := newRequestID()
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, rid))
		w.Header().Set("X-Request-Id", rid)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		s.authMiddleware(h).ServeHTTP(w, r)
		d := time.Since(start)
		if sw.status >= 500 {
			log.Printf("[error] %s %s %d %s rid=%s", r.Method, r.URL.Path, sw.status, d.Round(time.Millisecond), rid)
		}
		if d > time.Second {
			log.Printf("[slow] %s %s %d %s rid=%s", r.Method, r.URL.Path, sw.status, d.Round(time.Millisecond), rid)
		}
	})
}

// statusCapture records the response status code for slow-request logging.
type statusCapture struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (c *statusCapture) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *statusCapture) Write(b []byte) (int, error) {
	if !c.wrote {
		c.wrote = true
		c.status = http.StatusOK
	}
	return c.ResponseWriter.Write(b)
}

// Flush keeps SSE streaming working through the wrapper.
func (c *statusCapture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *statusCapture) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// ---- response helpers ----

func writeRaw(w http.ResponseWriter, code int, ctype string, b []byte) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if len(b) > 0 {
		w.Write(b)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	if raw, ok := v.(rawJSON); ok {
		writeRaw(w, code, "application/json; charset=utf-8", raw)
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{"error":"encode failed"}`)
		code = 500
	}
	writeRaw(w, code, "application/json; charset=utf-8", b)
}

func writeAny(w http.ResponseWriter, code int, v any) {
	writeJSON(w, code, v)
}

func writeText(w http.ResponseWriter, code int, text string) {
	writeRaw(w, code, "text/plain; charset=utf-8", []byte(text))
}

func writeBytes(w http.ResponseWriter, code int, b []byte, ctype string) {
	writeRaw(w, code, ctype, b)
}

func firstOr(q url.Values, key, def string) string {
	if v := q.Get(key); v != "" {
		return v
	}
	return def
}

func parseLimit(s string, def int) int {
	if strings.TrimSpace(s) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// readBody reads at most limit bytes; tooBig is true when the body exceeds limit.
func readBody(r *http.Request, limit int64) (body []byte, tooBig bool) {
	if r.ContentLength > limit {
		return nil, true
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, false
	}
	if int64(len(b)) > limit {
		return nil, true
	}
	return b, false
}

func parseJSONBody(b []byte) (map[string]any, bool) {
	if len(b) == 0 {
		return map[string]any{}, true
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

// ---- GET routes ----

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Path
	q := r.URL.Query()
	if strings.HasPrefix(u, "/assets/") {
		s.serveDist(w, r, "viewer", strings.TrimPrefix(u, "/"))
		return
	}
	if strings.HasPrefix(u, "/admin/assets/") {
		s.serveDist(w, r, "admin", strings.TrimPrefix(u, "/admin/"))
		return
	}
	if strings.HasPrefix(u, "/api/admin/") {
		s.handleAdmin(w, r)
		return
	}
	switch u {
	case "/", "/index.html":
		s.serveViewer(w, r)
		return
	case "/admin", "/admin.html", "/admin/":
		s.serveAdmin(w, r)
		return
	case "/healthz":
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/sw.js":
		s.serveAsset(w, r, "sw.js")
		return
	case "/manifest.webmanifest":
		s.serveAsset(w, r, "manifest.webmanifest")
		return
	case "/icon-192.png":
		s.serveAsset(w, r, "icon-192.png")
		return
	case "/icon-512.png":
		s.serveAsset(w, r, "icon-512.png")
		return
	case "/apple-touch-icon.png":
		s.serveAsset(w, r, "apple-touch-icon.png")
		return
	case "/api/me":
		s.handleMe(w, r)
		return
	case "/api/logout":
		s.handleLogout(w, r)
		return
	case "/api/events":
		s.handleEvents(w, r)
		return
	case "/api/catalog/status":
		s.handleCatalogStatus(w, r)
		return
	case "/api/catalog/watch/status":
		s.handleCatalogWatchStatus(w, r)
		return
	case "/api/catalog/watch":
		s.handleCatalogWatch(w, r)
		return
	case "/api/catalog/rescan":
		s.handleCatalogRescan(w, r)
		return
	case "/api/catalog/items":
		s.handleCatalogItems(w, r)
		return
	case "/api/catalog/subtitle", "/api/subtitle":
		s.handleCatalogSubtitle(w, r)
		return
	case "/api/favorites":
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"total": 0, "page": 1, "size": 60, "items": []any{}, "sid": ""})
			return
		}
		page := parseLimit(q.Get("page"), 1)
		size := parseLimit(q.Get("size"), 60)
		writeJSON(w, 200, s.catalogFavorites(page, size, strings.TrimSpace(q.Get("q")), s.reqUserKey(r), s.allowedLibraries(r)))
		return
	case "/api/play/history":
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "total": 0, "today": 0})
			return
		}
		writeJSON(w, 200, s.catalogPlayHistory(parseLimit(q.Get("limit"), 50), s.reqUserKey(r), s.allowedLibraries(r)))
		return
	case "/api/home/continue":
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""})
			return
		}
		writeJSON(w, 200, s.catalogHomeContinue(parseLimit(q.Get("limit"), 20), s.reqUserKey(r), s.allowedLibraries(r)))
		return
	case "/api/home/hero":
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""})
			return
		}
		writeJSON(w, 200, s.catalogHomeHero(parseLimit(q.Get("limit"), 8), s.allowedLibraries(r)))
		return
	case "/api/stream":
		s.handleCatalogStream(w, r)
		return
	case "/api/transcode":
		s.handleTranscode(w, r)
		return
	case "/api/emby/shots":
		s.handleCatalogShots(w, r)
		return
	case "/api/emby/shot":
		s.handleCatalogShot(w, r)
		return
	case "/api/emby/actor":
		s.handleCatalogActor(w, r)
		return
	case "/api/system-config":
		s.handleSystemConfig(w, r)
		return
	case "/api/notifications":
		s.handleNotifications(w, r)
		return
	case "/api/notify/log":
		s.handleNotifyLog(w, r)
		return
	case "/api/webhook/events":
		s.handleWebhookEvents(w, r)
		return
	case "/api/webhook/log":
		s.handleWebhookLog(w, r)
		return
	case "/api/webhook/inbound":
		s.handleWebhookInbound(w, r)
		return
	case "/api/disks":
		writeJSON(w, 200, map[string]any{"disks": s.disksInfo()})
		return
	case "/api/gaps/stats":
		s.handleGapStats(w, r)
		return
	case "/api/gaps/items":
		s.handleGapItems(w, r)
		return
	case "/api/gaps/batch/status":
		s.handleGapBatchStatus(w, r)
		return
	case "/api/mdc/job":
		s.handleMdcJob(w, r)
		return
	case "/api/capabilities", "/api/features":
		writeJSON(w, 200, s.featuresInfo())
		return
	case "/api/libs":
		writeJSON(w, 200, map[string]any{"libraries": s.filteredLibraries(r)})
		return
	case "/api/fs/list":
		writeJSON(w, 200, s.fsBrowse(firstOr(q, "root", "/")))
		return
	case "/api/lib/poster":
		if s.denyLibraryAccess(w, r, q.Get("lib"), false) {
			return
		}
		b := s.libPosterBytes(q.Get("lib"), q.Get("d"))
		if b == nil {
			writeJSON(w, 404, map[string]any{"error": "no poster"})
			return
		}
		writeBytes(w, 200, b, "image/jpeg")
		return
	case "/api/home/lib_latest":
		if s.catUsable() != nil {
			writeJSON(w, 200, s.catalogHomeLibLatest(q.Get("lib"), parseLimit(q.Get("limit"), 18), s.allowedLibraries(r)))
			return
		}
		writeJSON(w, 200, s.homeLibLatest(q.Get("lib"), parseLimit(q.Get("limit"), 18)))
		return
	}
	if !s.mdcEnabled() && mdcOnlyRoutes[u] {
		writeJSON(w, 404, map[string]any{"error": "mdc disabled", "code": "mdc_disabled"})
		return
	}
	switch u {
	case "/api/stats":
		writeJSON(w, 200, s.getStats())
	case "/api/tasks":
		s.handleTasks(w, r)
	case "/api/ids":
		s.handleIDs(w, r)
	case "/api/overview":
		s.handleOverview(w, r)
	case "/api/actresses":
		s.handleActresses(w, r)
	case "/api/logs":
		s.handleLogs(w, r)
	case "/api/config":
		s.handleConfig(w, r)
	case "/api/avatar":
		s.handleAvatar(w, r)
	case "/img":
		s.handleImg(w, r)
	case "/api/home/mdc_latest":
		if !s.mdcEnabled() {
			writeJSON(w, 200, map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "disabled": true})
			return
		}
		writeJSON(w, 200, s.homeMdcLatest(parseLimit(q.Get("limit"), 18)))
	case "/api/home/latest":
		if s.catUsable() != nil {
			writeJSON(w, 200, s.catalogHomeLatest(parseLimit(q.Get("limit"), 24), s.allowedLibraries(r)))
			return
		}
		writeJSON(w, 200, s.homeLatest(parseLimit(q.Get("limit"), 24)))
	case "/api/mdc/task":
		tid := q.Get("id")
		if !digitIDRe.MatchString(tid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		v, err := s.mdcTask(tid)
		if err != nil {
			if se, ok := err.(*statusError); ok {
				writeJSON(w, 502, map[string]any{"error": fmt.Sprintf("MDC 返回 %d", se.Code)})
				return
			}
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, v)
	case "/static/artplayer.js":
		s.serveAsset(w, r, "artplayer.js")
	case "/static/dplayer.js":
		s.serveAsset(w, r, "dplayer.js")
	case "/api/emby/playlist":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		if s.denyItemAccess(w, r, iid, false) {
			return
		}
		if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
			offset := -1
			if q.Get("offset") != "" {
				offset = parseLimit(q.Get("offset"), 0)
			}
			writeJSON(w, 200, s.catalogPlaylistWindow(iid, parseLimit(q.Get("limit"), 60), offset))
			return
		}
		writeJSON(w, 200, s.embyPlaylist(iid))
	case "/api/emby/play":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		if s.denyItemAccess(w, r, iid, true) {
			return
		}
		if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
			d, err := s.catalogPlay(iid, q.Get("ver"), s.reqUserKey(r))
			if err != nil {
				writeJSON(w, 404, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(w, 200, d)
			return
		}
		d, err := s.embyPlay(iid, q.Get("ver"))
		if err != nil {
			if se, ok := err.(*statusError); ok {
				writeJSON(w, 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code)})
				return
			}
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, d)
	case "/api/emby/detail":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		if s.denyItemAccess(w, r, iid, false) {
			return
		}
		if s.catUsable() != nil {
			if d := s.catalogDetail(iid, s.reqUserKey(r)); d != nil {
				writeJSON(w, 200, d)
				return
			}
		}
		d := s.embyDetail(iid)
		if e, ok := d["error"]; ok && e != nil && e != "" {
			writeJSON(w, 404, d)
			return
		}
		writeJSON(w, 200, d)
	case "/api/emby/image":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		if s.denyItemAccess(w, r, iid, false) {
			return
		}
		kind := q.Get("kind")
		if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
			s.handleCatalogImage(w, r, iid, kind)
			return
		}
		if kind == "" {
			kind = "backdrop"
		}
		b, localPath := s.embyImageBytes(iid, kind)
		if b == nil {
			writeText(w, 404, "not found")
			return
		}
		if localPath != "" {
			s.serveFile(w, r, localPath)
			return
		}
		writeBytes(w, 200, b, "image/jpeg")
	case "/api/local/stream":
		s.handleLocalStream(w, r)
	case "/api/emby/media":
		s.handleEmbyMedia(w, r)
	case "/api/emby/stream":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		if s.denyItemAccess(w, r, iid, true) {
			return
		}
		msid := q.Get("msid")
		base := s.embyPublicBase(r)
		loc := base + "/Videos/" + iid + "/stream?Static=true&MediaSourceId=" + pyQuote(msid, "") + "&api_key=" + pyQuote(s.embyToken(), "")
		w.Header().Set("Location", loc)
		w.Header().Set("Content-Length", "0")
		w.WriteHeader(302)
	case "/api/emby/overview":
		writeJSON(w, 200, s.embyOverview(q.Get("force") == "1"))
	case "/api/lib/play":
		if s.denyLibraryAccess(w, r, q.Get("lib"), true) {
			return
		}
		d, err := s.folderPlay(q.Get("lib"), q.Get("rel"), q.Get("ver"))
		if err != nil {
			writeJSON(w, 404, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, 200, d)
	case "/api/lib/detail":
		if s.denyLibraryAccess(w, r, q.Get("lib"), false) {
			return
		}
		d := s.folderDetail(q.Get("lib"), q.Get("rel"))
		if e, ok := d["error"]; ok && e != nil && e != "" {
			writeJSON(w, 404, d)
			return
		}
		writeJSON(w, 200, d)
	case "/api/lib/file":
		if s.denyLibraryAccess(w, r, q.Get("lib"), false) {
			return
		}
		b := s.folderFileBytes(q.Get("lib"), q.Get("rel"), q.Get("p"))
		if b == nil {
			writeJSON(w, 404, map[string]any{"error": "not found"})
			return
		}
		ct := mime.TypeByExtension(filepath.Ext(q.Get("p")))
		if ct == "" {
			ct = "image/jpeg"
		}
		writeBytes(w, 200, b, ct)
	case "/api/lib/items":
		lib := strings.TrimSpace(q.Get("lib"))
		if s.denyLibraryAccess(w, r, lib, false) {
			return
		}
		page := parseClampedInt(q.Get("page"), 1, 1, 100000)
		size := parseClampedInt(q.Get("size"), 60, 1, 60)
		d, ok := s.folderLibraryItems(lib, page, size)
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "not a folder lib"})
			return
		}
		writeJSON(w, 200, d)
	case "/api/emby/items":
		status, payload := s.embyItems(q, s.allowedLibraries(r))
		writeAny(w, status, payload)
	case "/api/emby/poster":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeJSON(w, 400, map[string]any{"error": "bad id"})
			return
		}
		if s.denyItemAccess(w, r, iid, false) {
			return
		}
		if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
			s.handleCatalogPoster(w, r, iid, q.Get("fid"))
			return
		}
		b, localPath := s.embyPosterBytes(iid)
		if b == nil {
			writeText(w, 404, "not found")
			return
		}
		if localPath != "" {
			s.serveFile(w, r, localPath)
			return
		}
		writeBytes(w, 200, b, "image/jpeg")
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	b, err := web.Asset(name)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	ct := "application/octet-stream"
	switch filepath.Ext(name) {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".js":
		ct = "application/javascript; charset=utf-8"
	case ".webmanifest":
		ct = "application/manifest+json; charset=utf-8"
	case ".png":
		ct = "image/png"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		w.Write(b)
	}
}

func (s *Server) serveViewer(w http.ResponseWriter, r *http.Request) {
	if b, err := web.Dist("viewer/index.html"); err == nil {
		writeRaw(w, 200, "text/html; charset=utf-8", b)
		return
	}
	s.serveAsset(w, r, "mma.html")
}

func (s *Server) serveAdmin(w http.ResponseWriter, r *http.Request) {
	if b, err := web.Dist("admin/index.html"); err == nil {
		writeRaw(w, 200, "text/html; charset=utf-8", b)
		return
	}
	s.serveAsset(w, r, "admin.html")
}

func (s *Server) serveDist(w http.ResponseWriter, r *http.Request, app, rel string) {
	b, err := web.Dist(app + "/" + rel)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "not found"})
		return
	}
	ct := "application/octet-stream"
	switch filepath.Ext(rel) {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".js":
		ct = "application/javascript; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	case ".png":
		ct = "image/png"
	case ".jpg", ".jpeg":
		ct = "image/jpeg"
	case ".webp":
		ct = "image/webp"
	case ".woff2":
		ct = "font/woff2"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		w.Write(b)
	}
}

// embyPublicBase returns the Emby base URL to use in redirects.
// When MMA_EMBY_URL is a loopback address (default), the request Host is used
// so browsers on the LAN can reach Emby directly (preserving the original behaviour).
func (s *Server) embyPublicBase(r *http.Request) string {
	base := strings.TrimRight(s.cfg.EmbyURL, "/")
	pu, err := url.Parse(base)
	if err != nil || pu.Hostname() == "" {
		return base
	}
	h := pu.Hostname()
	if h == "127.0.0.1" || h == "localhost" || h == "::1" {
		reqHost := r.Host
		if i := strings.Index(reqHost, ":"); i >= 0 {
			reqHost = reqHost[:i]
		}
		if reqHost == "" {
			reqHost = "127.0.0.1"
		}
		port := pu.Port()
		if port == "" {
			port = "8096"
		}
		return "http://" + reqHost + ":" + port
	}
	return base
}

// ---- task queries ----

func (s *Server) taskWhere(q url.Values) (string, []any) {
	st := q.Get("status")
	if st == "" {
		st = "all"
	}
	if _, ok := statusGroups[st]; !ok && st != "all" {
		st = "all"
	}
	f := q.Get("filter")
	if f == "" {
		f = "all"
	}
	if _, ok := taskFilters[f]; !ok {
		f = "all"
	}
	where := []string{taskFilters[f]}
	args := []any{}
	if grp := statusGroups[st]; grp != nil {
		ph := make([]string, len(grp))
		for i, v := range grp {
			ph[i] = "?"
			args = append(args, v)
		}
		where = append(where, "status in ("+strings.Join(ph, ",")+")")
	}
	if term := strings.TrimSpace(q.Get("q")); term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(number like ? or title like ? or actors like ? or target_path like ? or source_path like ?)")
		for i := 0; i < 5; i++ {
			args = append(args, like)
		}
	}
	return strings.Join(where, " and "), args
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := parseClampedInt(q.Get("page"), 1, 1, 100000)
	size := parseClampedInt(q.Get("size"), 30, 1, 60)
	where, args := s.taskWhere(q)
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	var total int64
	db.QueryRow("select count(*) from task where "+where, args...).Scan(&total)
	rows, err := queryMaps(db, "select "+taskCols+" from task where "+where+" order by id desc limit ? offset ?",
		append(args, size, (page-1)*size)...)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, s.rowToItem(r))
	}
	writeJSON(w, 200, map[string]any{"total": total, "page": page, "size": size, "items": items})
}

func (s *Server) handleIDs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := parseClampedInt(q.Get("limit"), 200, 1, 200)
	where, args := s.taskWhere(q)
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	var total int64
	db.QueryRow("select count(*) from task where "+where, args...).Scan(&total)
	ids := []int64{}
	if rows, err := db.Query("select id from task where "+where+" order by id desc limit ?", append(args, limit)...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"total": total, "ids": ids})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	st := s.getStats()
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	rows, err := queryMaps(db, "select "+taskCols+" from task order by id desc limit 10")
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	recent := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		recent = append(recent, s.rowToItem(x))
	}
	writeJSON(w, 200, map[string]any{"stats": st, "disks": s.disksInfo(), "recent": recent})
}

func (s *Server) handleActresses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("q"))
	page := parseClampedInt(q.Get("page"), 1, 1, 100000)
	size := parseClampedInt(q.Get("size"), 48, 1, 96)
	where := []string{"visibility = 'active'"}
	args := []any{}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(canonical_name like ? or aliases like ?)")
		args = append(args, like, like)
	}
	w0 := strings.Join(where, " and ")
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	var total int64
	db.QueryRow("select count(*) from actress_profile where "+w0, args...).Scan(&total)
	rows, err := queryMaps(db, "select id, canonical_name, work_count, avatar_path from actress_profile where "+w0+
		" order by work_count desc, id asc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		av := ""
		if mapStr(x, "avatar_path") != "" {
			av = fmt.Sprintf("/api/avatar?id=%d", numInt64(x["id"]))
		}
		items = append(items, map[string]any{
			"id": x["id"], "name": x["canonical_name"], "work_count": x["work_count"], "avatar": av,
		})
	}
	writeJSON(w, 200, map[string]any{"total": total, "page": page, "size": size, "items": items})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lvl := q.Get("level")
	if lvl == "" {
		lvl = "all"
	}
	tid := strings.TrimSpace(q.Get("task_id"))
	page := parseClampedInt(q.Get("page"), 1, 1, 100000)
	size := parseClampedInt(q.Get("size"), 50, 1, 200)
	where := []string{"1=1"}
	args := []any{}
	if lvl == "Error" || lvl == "Warn" || lvl == "Info" {
		where = append(where, "level = ?")
		args = append(args, lvl)
	}
	if tid != "" {
		if n, err := strconv.ParseInt(tid, 10, 64); err == nil {
			where = append(where, "task_id = ?")
			args = append(args, n)
		}
	}
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	rows, err := queryMaps(db, "select id, task_id, stage, level, message from log where "+
		strings.Join(where, " and ")+" order by id desc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		items = append(items, map[string]any{
			"id": x["id"], "task_id": x["task_id"], "stage": x["stage"], "level": x["level"], "message": x["message"],
		})
	}
	writeJSON(w, 200, map[string]any{"items": items, "page": page, "size": size, "has_more": len(items) == size})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	privileged := true
	if u := currentAuthUser(r); u != nil && !u.Can(permMetadataEdit) {
		privileged = false
	}
	if !s.mdcEnabled() {
		out := map[string]any{
			"config": map[string]any{}, "disks": s.disksInfo(), "db": nil,
			"path_map": s.pathMapJSON(), "mdc": false,
		}
		if !privileged {
			out = map[string]any{"config": map[string]any{}, "disks": s.disksInfoPublic(), "db": nil, "path_map": []any{}, "mdc": false}
		}
		writeJSON(w, 200, out)
		return
	}
	if !privileged {
		writeJSON(w, 200, map[string]any{
			"config": map[string]any{}, "disks": s.disksInfoPublic(), "db": nil,
			"path_map": []any{}, "mdc": true,
		})
		return
	}
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	counts := map[string]int64{}
	for _, t := range []string{"task", "log", "actress_profile", "manual_job", "wash_record"} {
		var n int64
		if err := db.QueryRow("select count(*) from " + t).Scan(&n); err == nil {
			counts[t] = n
		}
	}
	var size int64
	for _, suf := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(s.cfg.MdcDB + suf); err == nil {
			size += st.Size()
		}
	}
	writeJSON(w, 200, map[string]any{
		"config": s.loadMdcConfigSanitized(), "disks": s.disksInfo(),
		"db": map[string]any{"size": size, "counts": counts}, "path_map": s.pathMapJSON(),
	})
}

func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	aid, err := strconv.Atoi(q.Get("id"))
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "bad id"})
		return
	}
	db, err := s.mdcDB()
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	rows, err := queryMaps(db, "select avatar_path from actress_profile where id = ?", aid)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	if len(rows) == 0 || mapStr(rows[0], "avatar_path") == "" {
		writeText(w, 404, "not found")
		return
	}
	name := pyBasename(mapStr(rows[0], "avatar_path"))
	hp := filepath.Join(s.cfg.ActorPhotos, name)
	if !fileExists(hp) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, hp)
}

var imgExtAllow = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".avif": true,
}

// handleImg serves an image referenced by a container path (e.g. /img?p=/av1/.../poster.jpg).
// The mapped path is resolved and checked against the mapped root so ".." and symlinks
// cannot escape. Only image extensions are served, and catalog paths are gated by the
// owning library's ACL (other mapped paths need metadata.edit).
func (s *Server) handleImg(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	if p == "" || !imgExtAllow[strings.ToLower(filepath.Ext(p))] {
		writeText(w, 404, "not found")
		return
	}
	hp, root, ok := s.hostPathRoot(p)
	if !ok || hp == "" {
		writeText(w, 404, "not found")
		return
	}
	rp := realPath(hp)
	rr := realPath(strings.TrimRight(root, "/"))
	if !isWithin(rr, rp) || !fileExists(rp) {
		writeText(w, 404, "not found")
		return
	}
	if u := currentAuthUser(r); u != nil && !u.IsAdmin && !u.IsOwner {
		if lib := s.libraryOfHostPath(rp); lib != "" {
			if !s.canViewLibrary(u, lib) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
				return
			}
		} else if !u.Can(permMetadataEdit) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
			return
		}
	}
	s.serveFile(w, r, rp)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, hp string) {
	f, err := os.Open(hp)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeText(w, 404, "not found")
		return
	}
	ct := mime.TypeByExtension(filepath.Ext(hp))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Cache-Control", "max-age=3600")
	w.WriteHeader(200)
	if r.Method == http.MethodHead {
		return
	}
	io.CopyBuffer(w, f, make([]byte, 256*1024))
}

// handleLocalStream mirrors _local_stream: single-range file streaming.
func (s *Server) handleLocalStream(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	if p == "" {
		writeJSON(w, 400, map[string]any{"error": "bad path"})
		return
	}
	hp := realPath(p)
	if !s.allowedMediaFile(hp) || !fileExists(hp) {
		// same body/type as the Python handler's _send(404, '{"error":"not found"}', "text/plain")
		writeRaw(w, 404, "text/plain", []byte(`{"error":"not found"}`))
		return
	}
	if lib := s.libraryOfHostPath(hp); lib != "" {
		if s.denyLibraryAccess(w, r, lib, true) {
			return
		}
	} else if u := currentAuthUser(r); u != nil && !u.IsAdmin && !u.IsOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	f, err := os.Open(hp)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	size := st.Size()
	ctype := mime.TypeByExtension(filepath.Ext(hp))
	if ctype == "" {
		ctype = "video/mp4"
	}
	start, end, code := int64(0), size-1, 200
	if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
		spec := strings.TrimSpace(strings.Split(rng[6:], ",")[0])
		a, b, _ := strings.Cut(spec, "-")
		valid := true
		if a == "" {
			n, err := strconv.ParseInt(b, 10, 64)
			if err != nil {
				valid = false
			} else {
				start = size - n
				if start < 0 {
					start = 0
				}
			}
		} else {
			v, err := strconv.ParseInt(a, 10, 64)
			if err != nil {
				valid = false
			} else {
				start = v
				if b != "" {
					if e, err := strconv.ParseInt(b, 10, 64); err == nil && e < size-1 {
						end = e
					}
				}
			}
		}
		if !valid {
			start, end = 0, size-1
		} else {
			if start > end || start >= size {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
				w.Header().Set("Content-Length", "0")
				w.WriteHeader(416)
				return
			}
			code = 206
		}
	}
	length := end - start + 1
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if code == 206 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return
	}
	buf := make([]byte, 256*1024)
	left := length
	for left > 0 {
		n := int64(len(buf))
		if n > left {
			n = left
		}
		read, err := f.Read(buf[:n])
		if read > 0 {
			if _, werr := w.Write(buf[:read]); werr != nil {
				return
			}
			left -= int64(read)
		}
		if err != nil {
			return
		}
	}
}

// ---- POST routes ----

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/admin/") {
		s.handleAdmin(w, r)
		return
	}
	switch r.URL.Path {
	case "/api/login":
		s.handleLogin(w, r)
	case "/api/logout":
		s.handleLogout(w, r)
	case "/api/me/password":
		s.handleChangePW(w, r)
	case "/api/libs":
		s.handleLibsPost(w, r)
	case "/api/features":
		s.handleFeaturesPost(w, r)
	case "/api/action":
		if !s.mdcEnabled() {
			writeJSON(w, 409, map[string]any{"error": "mdc disabled", "code": "mdc_disabled"})
			return
		}
		s.handleAction(w, r)
	case "/api/emby/action":
		s.handleEmbyAction(w, r)
	case "/api/emby/progress":
		s.handleEmbyProgress(w, r)
	case "/api/catalog/rescan":
		s.handleCatalogRescan(w, r)
	case "/api/catalog/watch":
		s.handleCatalogWatch(w, r)
	case "/api/system-config":
		s.handleSystemConfig(w, r)
	case "/api/libs/reorder":
		s.handleLibsReorder(w, r)
	case "/api/notify/test":
		s.handleNotifyTest(w, r)
	case "/api/webhook/test":
		s.handleWebhookTest(w, r)
	case "/api/webhook/retry":
		s.handleWebhookRetry(w, r)
	case "/api/webhook/inbound":
		s.handleWebhookInbound(w, r)
	case "/api/notify/import-emby":
		s.handleNotifyImportEmby(w, r)
	case "/api/notifications":
		s.handleNotifications(w, r)
	case "/api/gaps/batch/restart":
		s.handleGapBatchRestart(w, r)
	default:
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

func (s *Server) handleLibsPost(w http.ResponseWriter, r *http.Request) {
	oldLibs := s.getLibraries()
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	raw, exists := req["libraries"]
	if !exists {
		writeJSON(w, 400, map[string]any{"error": "missing libraries"})
		return
	}
	arr, ok := raw.([]any)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad libraries"})
		return
	}
	out := []Library{}
	seen := map[string]bool{}
	for _, x := range arr {
		c, ok := s.cleanLib(x)
		if !ok {
			nm, src := "", ""
			if m := asMap(x); m != nil {
				nm, src = pyStr(m["name"]), pyStr(m["source"])
			} else {
				nm = pyStr(x)
			}
			hint := ""
			if src == "emby" {
				hint = "（Emby 库路径必须在 115 媒体库 /Media/115/ 下）"
			}
			writeJSON(w, 400, map[string]any{"error": "无效媒体库: " + nm + hint})
			return
		}
		if seen[c.Name] {
			writeJSON(w, 400, map[string]any{"error": "duplicate name: " + c.Name})
			return
		}
		if c.Source != "emby" {
			rp := s.resolveHostPath(c.Path)
			if !dirExists(rp) {
				writeJSON(w, 400, map[string]any{"error": "路径不存在: " + rp})
				return
			}
		}
		seen[c.Name] = true
		out = append(out, c)
	}
	if !s.saveLibraries(out) {
		writeJSON(w, 500, map[string]any{"error": "write config failed"})
		return
	}
	s.embyOVMu.Lock()
	s.embyOVSet = false
	s.embyOVMu.Unlock()
	s.homeLatestMu.Lock()
	s.homeLatestV = nil
	s.homeLatestMu.Unlock()
	s.homeLibMu.Lock()
	s.homeLib = map[string]*homeLibCache{}
	s.homeLibMu.Unlock()
	s.clearLibScan()
	if c := s.cat; c != nil && c.enabled && c.db != nil {
		oldBy := map[string]Library{}
		for _, l := range oldLibs {
			oldBy[l.Name] = l
		}
		changed := []string{}
		for _, l := range out {
			if o, ok := oldBy[l.Name]; !ok || o.Path != l.Path || o.Source != l.Source {
				changed = append(changed, l.Name)
			}
		}
		c.invalidateItemsCache()
		if len(changed) > 0 {
			c.rescanLibs(false, changed)
		} else {
			go func() {
				_ = c.syncLibraries()
				c.recomputeStats()
				c.ftsEnsure()
			}()
		}
		c.refreshWatch()
	}
	writeJSON(w, 200, s.libsState())
}

func (s *Server) handleFeaturesPost(w http.ResponseWriter, r *http.Request) {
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
	if v, present := req["mdc"]; present {
		err := s.cfgStore.update(func(cfg map[string]any) error {
			feats := asMap(cfg["features"])
			if feats == nil {
				feats = map[string]any{}
			}
			if v == nil || v == "auto" {
				delete(feats, "mdc")
			} else if b, isBool := v.(bool); isBool {
				feats["mdc"] = b
			} else {
				return errBadMdc
			}
			if len(feats) > 0 {
				cfg["features"] = feats
			} else {
				delete(cfg, "features")
			}
			return nil
		})
		if errors.Is(err, errBadMdc) {
			writeJSON(w, 400, map[string]any{"error": "bad mdc value"})
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": "write config failed"})
			return
		}
	}
	writeJSON(w, 200, s.resolveFeatures())
}

func parseIDList(req map[string]any) ([]int64, bool) {
	raw, ok := req["ids"]
	if !ok || raw == nil {
		if idv, has := req["id"]; has && idv != nil {
			raw = []any{idv}
		} else {
			raw = []any{}
		}
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(arr) > 200 {
		arr = arr[:200]
	}
	ids := make([]int64, 0, len(arr))
	for _, x := range arr {
		switch t := x.(type) {
		case float64:
			ids = append(ids, int64(t))
		case string:
			n, err := strconv.ParseInt(t, 10, 64)
			if err != nil {
				return nil, false
			}
			ids = append(ids, n)
		default:
			return nil, false
		}
	}
	return ids, true
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	act := pyStr(req["action"])
	ids, ok := parseIDList(req)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	if len(ids) == 0 {
		writeJSON(w, 400, map[string]any{"error": "no ids"})
		return
	}
	switch act {
	case "delete":
		out := []map[string]any{}
		var deleted int64
		for _, tid := range ids {
			code, text := s.mdcRequest(fmt.Sprintf("/api/tasks/%d", tid), nil, "DELETE")
			n := int64(0)
			if j := jsonObj(text); j != nil {
				if v, ok := mapInt64(j, "deleted_task_count"); ok && v != 0 {
					n = v
				} else if v, ok := mapInt64(j, "total_count"); ok {
					n = v
				}
			}
			deleted += n
			out = append(out, map[string]any{"id": tid, "code": code, "deleted": n, "body": truncateRunes(text, 300)})
		}
		s.invalidateStats()
		s.invalidateMdcDirs()
		bad := []map[string]any{}
		for _, o := range out {
			if numInt(o["code"]) >= 400 {
				bad = append(bad, o)
			}
		}
		status := 200
		if len(bad) > 0 {
			status = 207
		}
		writeJSON(w, status, map[string]any{"deleted": deleted, "results": out, "failed": bad})
	case "retranslate", "reorganize":
		p := "/api/tasks/retranslate"
		if act == "reorganize" {
			p = "/api/tasks/reorganize"
		}
		code, text := s.mdcRequest(p, map[string]any{"task_ids": ids}, "POST")
		s.invalidateStats()
		if text == "" {
			text = "{}"
		}
		writeRaw(w, code, "application/json; charset=utf-8", []byte(text))
	case "restart", "stop":
		out := []map[string]any{}
		for _, tid := range ids {
			action := "restart"
			if act == "stop" {
				action = "stop"
			}
			code, text := s.mdcRequest(fmt.Sprintf("/api/tasks/%d/%s", tid, action), map[string]any{}, "POST")
			out = append(out, map[string]any{"id": tid, "code": code, "body": truncateRunes(text, 300)})
		}
		s.invalidateStats()
		bad := []map[string]any{}
		for _, o := range out {
			if numInt(o["code"]) >= 400 {
				bad = append(bad, o)
			}
		}
		status := 200
		if len(bad) > 0 {
			status = 207
		}
		writeJSON(w, status, map[string]any{"results": out, "failed": bad})
	default:
		writeJSON(w, 400, map[string]any{"error": "unknown action"})
	}
}

func (s *Server) handleEmbyAction(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	act := pyStr(req["action"])
	iid := pyStr(req["id"])
	if !hexIDRe.MatchString(iid) {
		writeJSON(w, 400, map[string]any{"error": "bad id"})
		return
	}
	if s.denyItemAccess(w, r, iid, false) {
		return
	}
	if s.catUsable() != nil && s.catItemByPublic(iid) != nil &&
		(act == "favorite" || act == "unfavorite" || act == "played" || act == "unplayed") {
		fileID := mapInt64Must(req, "file_id")
		if s.catalogAction(iid, act, fileID, s.reqUserKey(r)) {
			writeJSON(w, 200, map[string]any{"ok": true, "local": true, "catalog": true, "file_id": fileID})
			return
		}
	}
	status, payload := s.embyAction(act, iid)
	writeJSON(w, status, payload)
}

func (s *Server) handleEmbyProgress(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	iid := pyStr(req["id"])
	if !hexIDRe.MatchString(iid) {
		writeJSON(w, 400, map[string]any{"error": "bad id"})
		return
	}
	if s.denyItemAccess(w, r, iid, true) {
		return
	}
	if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
		ticks := mapInt64Must(req, "ticks")
		durTicks := mapInt64Must(req, "duration_ticks")
		stopped, _ := req["stopped"].(bool)
		s.catalogProgressSave(iid, pyStr(req["ver"]), ticks, durTicks, stopped, s.reqUserKey(r))
		writeJSON(w, 200, map[string]any{"ok": true, "local": true, "catalog": true})
		return
	}
	writeJSON(w, 200, s.embyProgress(req))
}

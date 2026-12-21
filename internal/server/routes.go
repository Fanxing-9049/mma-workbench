package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mma/internal/httpapi"
)

var errBadMdc = errors.New("bad mdc value")

const taskCols = "id,number,title,actors,parse_result,image_result,metadata,status,trigger,link_mode," +
	"error_message,target_path,source_path,started_at,end_at,created_at"

// Handler returns the HTTP handler implementing the full MMA API.

func (s *Server) Handler() http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := requestIDFromContext(r.Context())
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic serving request", "method", r.Method, "path", r.URL.Path, "rid", rid, "panic", fmt.Sprint(rec))
				// best effort: if headers were already sent this is a no-op.
				writeErr(w, 500, fmt.Sprint(rec))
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
			writeErr(w, 405, "method not allowed")
		default:
			writeErr(w, 405, "method not allowed")
		}
	})
	// httpapi.Wrap puts security headers and request id on every response,
	// including authMiddleware's own 401/login-page replies.
	return httpapi.Wrap(s.authMiddleware(h))
}

// ---- response helpers (thin aliases over internal/httpapi) ----

// rawJSON is the server-side alias of httpapi.RawJSON.

type rawJSON = httpapi.RawJSON

func requestIDFromContext(ctx context.Context) string { return httpapi.RequestID(ctx) }

func writeRaw(w http.ResponseWriter, code int, ctype string, b []byte) {
	httpapi.WriteRaw(w, code, ctype, b)
}

func writeJSON(w http.ResponseWriter, code int, v any) { httpapi.WriteJSON(w, code, v) }

func writeAny(w http.ResponseWriter, code int, v any) { httpapi.WriteAny(w, code, v) }

func writeText(w http.ResponseWriter, code int, text string) { httpapi.WriteText(w, code, text) }

func writeBytes(w http.ResponseWriter, code int, b []byte, ctype string) {
	httpapi.WriteBytes(w, code, b, ctype)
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
			writeErr(w, 404, "no poster")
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
			writeErr(w, 400, "bad id")
			return
		}
		v, err := s.mdcTask(tid)
		if err != nil {
			if se, ok := err.(*statusError); ok {
				writeErr(w, 502, fmt.Sprintf("MDC 返回 %d", se.Code))
				return
			}
			writeErr(w, 500, err.Error())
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
			writeErr(w, 400, "bad id")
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
			writeErr(w, 400, "bad id")
			return
		}
		if s.denyItemAccess(w, r, iid, true) {
			return
		}
		if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
			d, err := s.catalogPlay(iid, q.Get("ver"), s.reqUserKey(r))
			if err != nil {
				writeErr(w, 404, err.Error())
				return
			}
			writeJSON(w, 200, d)
			return
		}
		d, err := s.embyPlay(iid, q.Get("ver"))
		if err != nil {
			if se, ok := err.(*statusError); ok {
				writeErr(w, 502, fmt.Sprintf("Emby 返回 %d", se.Code))
				return
			}
			writeErr(w, 404, err.Error())
			return
		}
		writeJSON(w, 200, d)
	case "/api/emby/detail":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeErr(w, 400, "bad id")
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
			writeErr(w, 400, "bad id")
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
			writeErr(w, 400, "bad id")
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
			writeErr(w, 404, err.Error())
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
			writeErr(w, 404, "not found")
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
			writeErr(w, 400, "not a folder lib")
			return
		}
		writeJSON(w, 200, d)
	case "/api/emby/items":
		status, payload := s.embyItems(q, s.allowedLibraries(r))
		writeAny(w, status, payload)
	case "/api/emby/poster":
		iid := q.Get("id")
		if !hexIDRe.MatchString(iid) {
			writeErr(w, 400, "bad id")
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
		writeErr(w, 404, "not found")
	}
}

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
		writeErr(w, 404, "not found")
	}
}

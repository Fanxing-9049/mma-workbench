package server

import (
	"net/http"
	"net/url"
	"strings"
	"time"
)

var getRoutesEarly = map[string]func(*Server, http.ResponseWriter, *http.Request, url.Values){
	"/": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveViewer(w, r)
		return
	},
	"/index.html": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveViewer(w, r)
		return
	},
	"/admin": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAdmin(w, r)
		return
	},
	"/admin.html": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAdmin(w, r)
		return
	},
	"/admin/": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAdmin(w, r)
		return
	},
	"/healthz": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	},
	"/sw.js": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "sw.js")
		return
	},
	"/manifest.webmanifest": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "manifest.webmanifest")
		return
	},
	"/icon-192.png": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "icon-192.png")
		return
	},
	"/icon-512.png": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "icon-512.png")
		return
	},
	"/apple-touch-icon.png": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "apple-touch-icon.png")
		return
	},
	"/api/me": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleMe(w, r)
		return
	},
	"/api/logout": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleLogout(w, r)
		return
	},
	"/api/events": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleEvents(w, r)
		return
	},
	"/api/catalog/status": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogStatus(w, r)
		return
	},
	"/api/catalog/watch/status": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogWatchStatus(w, r)
		return
	},
	"/api/catalog/watch": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogWatch(w, r)
		return
	},
	"/api/catalog/rescan": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogRescan(w, r)
		return
	},
	"/api/catalog/items": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogItems(w, r)
		return
	},
	"/api/catalog/subtitle": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogSubtitle(w, r)
		return
	},
	"/api/subtitle": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogSubtitle(w, r)
		return
	},
	"/api/favorites": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"total": 0, "page": 1, "size": 60, "items": []any{}, "sid": ""})
			return
		}
		page := parseLimit(q.Get("page"), 1)
		size := parseLimit(q.Get("size"), 60)
		writeJSON(w, 200, s.catalogFavorites(page, size, strings.TrimSpace(q.Get("q")), s.reqUserKey(r), s.allowedLibraries(r)))
		return
	},
	"/api/play/history": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "total": 0, "today": 0})
			return
		}
		writeJSON(w, 200, s.catalogPlayHistory(parseLimit(q.Get("limit"), 50), s.reqUserKey(r), s.allowedLibraries(r)))
		return
	},
	"/api/home/continue": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""})
			return
		}
		writeJSON(w, 200, s.catalogHomeContinue(parseLimit(q.Get("limit"), 20), s.reqUserKey(r), s.allowedLibraries(r)))
		return
	},
	"/api/home/hero": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.catUsable() == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""})
			return
		}
		writeJSON(w, 200, s.catalogHomeHero(parseLimit(q.Get("limit"), 8), s.allowedLibraries(r)))
		return
	},
	"/api/stream": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogStream(w, r)
		return
	},
	"/api/transcode": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleTranscode(w, r)
		return
	},
	"/api/hls/master.m3u8": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleWebHLSPlaylist(w, r)
		return
	},
	"/api/hls/segment": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleWebHLSSegment(w, r)
		return
	},
	"/api/emby/shots": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogShots(w, r)
		return
	},
	"/api/emby/shot": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogShot(w, r)
		return
	},
	"/api/emby/epthumb": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogEpThumb(w, r)
		return
	},
	"/api/emby/actor": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleCatalogActor(w, r)
		return
	},
	"/api/system-config": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleSystemConfig(w, r)
		return
	},
	"/api/notifications": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleNotifications(w, r)
		return
	},
	"/api/notify/log": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleNotifyLog(w, r)
		return
	},
	"/api/webhook/events": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleWebhookEvents(w, r)
		return
	},
	"/api/webhook/log": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleWebhookLog(w, r)
		return
	},
	"/api/webhook/inbound": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleWebhookInbound(w, r)
		return
	},
	"/api/disks": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, map[string]any{"disks": s.disksInfo()})
		return
	},
	"/api/gaps/stats": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleGapStats(w, r)
		return
	},
	"/api/gaps/items": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleGapItems(w, r)
		return
	},
	"/api/gaps/western/queues": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleWesternQueues(w, r)
		return
	},
	"/api/gaps/batch/status": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleGapBatchStatus(w, r)
		return
	},
	"/api/mdc/job": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleMdcJob(w, r)
		return
	},
	"/api/capabilities": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, s.featuresInfo())
		return
	},
	"/api/features": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, s.featuresInfo())
		return
	},
	"/api/libs": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, map[string]any{"libraries": s.filteredLibraries(r)})
		return
	},
	"/api/fs/list": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, s.fsBrowse(firstOr(q, "root", "/")))
		return
	},
	"/api/lib/poster": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/home/lib_latest": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.catUsable() != nil {
			writeJSON(w, 200, s.catalogHomeLibLatest(q.Get("lib"), parseLimit(q.Get("limit"), 18), s.allowedLibraries(r)))
			return
		}
		writeJSON(w, 200, s.homeLibLatest(q.Get("lib"), parseLimit(q.Get("limit"), 18)))
		return
	},
}

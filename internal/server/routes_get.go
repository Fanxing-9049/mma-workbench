package server

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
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

var getRoutesMain = map[string]func(*Server, http.ResponseWriter, *http.Request, url.Values){
	"/api/stats": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, s.getStats())
	},
	"/api/tasks": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleTasks(w, r)
	},
	"/api/ids": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleIDs(w, r)
	},
	"/api/overview": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleOverview(w, r)
	},
	"/api/actresses": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleActresses(w, r)
	},
	"/api/logs": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleLogs(w, r)
	},
	"/api/config": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleConfig(w, r)
	},
	"/api/avatar": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleAvatar(w, r)
	},
	"/img": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleImg(w, r)
	},
	"/api/home/mdc_latest": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if !s.mdcEnabled() {
			writeJSON(w, 200, map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "disabled": true})
			return
		}
		writeJSON(w, 200, s.homeMdcLatest(parseLimit(q.Get("limit"), 18)))
	},
	"/api/home/latest": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.catUsable() != nil {
			writeJSON(w, 200, s.catalogHomeLatest(parseLimit(q.Get("limit"), 24), s.allowedLibraries(r)))
			return
		}
		writeJSON(w, 200, s.homeLatest(parseLimit(q.Get("limit"), 24)))
	},
	"/api/mdc/task": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/static/artplayer.js": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "artplayer.js")
	},
	"/static/dplayer.js": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.serveAsset(w, r, "dplayer.js")
	},
	"/api/emby/playlist": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/emby/play": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/emby/detail": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/emby/image": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/local/stream": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleLocalStream(w, r)
	},
	"/api/emby/media": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleEmbyMedia(w, r)
	},
	"/api/emby/stream": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/emby/overview": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		writeJSON(w, 200, s.embyOverview(q.Get("force") == "1"))
	},
	"/api/lib/stream": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		s.handleLibStream(w, r)
		return
	},
	"/api/lib/play": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.denyLibraryAccess(w, r, q.Get("lib"), true) {
			return
		}
		d, err := s.folderPlay(q.Get("lib"), q.Get("rel"), q.Get("ver"))
		if err != nil {
			writeErr(w, 404, err.Error())
			return
		}
		writeJSON(w, 200, d)
	},
	"/api/lib/detail": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		if s.denyLibraryAccess(w, r, q.Get("lib"), false) {
			return
		}
		d := s.folderDetail(q.Get("lib"), q.Get("rel"))
		if e, ok := d["error"]; ok && e != nil && e != "" {
			writeJSON(w, 404, d)
			return
		}
		writeJSON(w, 200, d)
	},
	"/api/lib/file": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/lib/items": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
	"/api/emby/items": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
		status, payload := s.embyItems(q, s.allowedLibraries(r))
		writeAny(w, status, payload)
	},
	"/api/emby/poster": func(s *Server, w http.ResponseWriter, r *http.Request, q url.Values) {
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
	},
}

// ---- GET routes ----

package server

import (
	"net/http"
	"strings"
)

// apiRoute is one entry of the declarative API route table. It is the single
// source of truth for which /api/* paths require authentication and which
// permission they need; handlers still dispatch in routes.go for now, and
// TestAPIRouteTableCoversHandlers fails if a handled path is missing here.
type apiRoute struct {
	Method  string
	Path    string
	Perm    string
	Public  bool
	Handler func(*Server, http.ResponseWriter, *http.Request)
}

type routePrefix struct {
	Prefix string
	Perm   string
}

// apiRouteSpecs is the declarative auth/permission table. Handlers are
// resolved from the existing route maps at init and stored on the final
// apiRouteTable, which is the single dispatch registry.
var apiRouteSpecs = []apiRoute{
	// ---- public (no session) ----
	{Method: http.MethodGet, Path: "/healthz", Public: true},
	{Method: http.MethodPost, Path: "/api/login", Public: true},
	{Method: http.MethodGet, Path: "/api/logout", Public: true},
	{Method: http.MethodPost, Path: "/api/logout", Public: true},
	{Method: http.MethodGet, Path: "/api/me", Public: true},
	{Method: http.MethodGet, Path: "/api/webhook/inbound", Public: true},
	{Method: http.MethodPost, Path: "/api/webhook/inbound", Public: true},

	// ---- authenticated, any role ----
	{Method: http.MethodPost, Path: "/api/me/password"},

	// ---- library.view (GET browsing) ----
	{Method: http.MethodGet, Path: "/api/events", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/catalog/status", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/catalog/watch/status", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/catalog/watch", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/catalog/items", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/catalog/subtitle", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/subtitle", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/favorites", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/play/history", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/home/continue", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/home/hero", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/home/latest", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/home/lib_latest", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/home/mdc_latest", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/items", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/detail", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/image", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/poster", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/playlist", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/shots", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/shot", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/epthumb", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/actor", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/emby/overview", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/lib/items", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/lib/detail", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/lib/file", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/lib/poster", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/libs", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/capabilities", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/features", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/notifications", Perm: permLibraryView},
	{Method: http.MethodPost, Path: "/api/notifications", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/avatar", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/img", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/stats", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/tasks", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/ids", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/overview", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/actresses", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/mdc/job", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/gaps/stats", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/gaps/items", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/gaps/western/queues", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/gaps/batch/status", Perm: permLibraryView},
	{Method: http.MethodPost, Path: "/api/emby/action", Perm: permLibraryView},

	// ---- library.play ----
	{Method: http.MethodGet, Path: "/api/stream", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/transcode", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/hls/master.m3u8", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/hls/segment", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/local/stream", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/emby/media", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/emby/play", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/emby/stream", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/lib/stream", Perm: permLibraryPlay},
	{Method: http.MethodGet, Path: "/api/lib/play", Perm: permLibraryPlay},
	{Method: http.MethodPost, Path: "/api/emby/progress", Perm: permLibraryPlay},

	// ---- library.manage ----
	{Method: http.MethodPost, Path: "/api/libs", Perm: permLibraryManage},
	{Method: http.MethodPost, Path: "/api/libs/reorder", Perm: permLibraryManage},
	{Method: http.MethodGet, Path: "/api/fs/list", Perm: permLibraryManage},

	// ---- library.scan ----
	{Method: http.MethodPost, Path: "/api/catalog/rescan", Perm: permLibraryScan},
	{Method: http.MethodPost, Path: "/api/catalog/watch", Perm: permLibraryScan},

	// ---- metadata.edit ----
	{Method: http.MethodPost, Path: "/api/action", Perm: permMetadataEdit},
	{Method: http.MethodGet, Path: "/api/mdc/task", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/gaps/batch/restart", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/gaps/batch/episodes", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/gaps/batch/tmdb", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/item/scrape", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/item/scrape/episodes", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/notify/test", Perm: permMetadataEdit},
	{Method: http.MethodPost, Path: "/api/notify/import-emby", Perm: permMetadataEdit},
	{Method: http.MethodGet, Path: "/api/disks", Perm: permMetadataEdit},

	// ---- logs.view ----
	{Method: http.MethodGet, Path: "/api/logs", Perm: permLogsView},
	{Method: http.MethodGet, Path: "/api/notify/log", Perm: permLogsView},
	{Method: http.MethodGet, Path: "/api/webhook/events", Perm: permLogsView},
	{Method: http.MethodGet, Path: "/api/webhook/log", Perm: permLogsView},

	// ---- system.settings ----
	{Method: http.MethodGet, Path: "/api/system-config", Perm: permLibraryView},
	{Method: http.MethodGet, Path: "/api/config", Perm: permLibraryView},
	{Method: http.MethodPost, Path: "/api/system-config", Perm: permSystemSettings},
	{Method: http.MethodPost, Path: "/api/features", Perm: permSystemSettings},
	{Method: http.MethodPost, Path: "/api/webhook/test", Perm: permSystemSettings},
	{Method: http.MethodPost, Path: "/api/webhook/retry", Perm: permSystemSettings},
	{Method: http.MethodGet, Path: "/api/metrics", Perm: permSystemSettings},
}

// apiRoutePrefixes are checked when no exact route matches. Longer/more
// specific prefixes come first.
var apiRoutePrefixes = []routePrefix{
	{"/api/admin/audit", permLogsView},
	{"/api/admin/libraries", permLibraryManage},
	{"/api/admin/users", permUserManage},
	{"/api/admin/roles", permUserManage},
	{"/api/admin/", permUserManage},
	{"/api/gaps/", permLibraryView},
}

func resolveRouteHandler(method, path string) func(*Server, http.ResponseWriter, *http.Request) {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	switch method {
	case http.MethodGet:
		if h, ok := getRoutesEarly[path]; ok {
			return func(s *Server, w http.ResponseWriter, r *http.Request) { h(s, w, r, r.URL.Query()) }
		}
		if h, ok := getRoutesMain[path]; ok {
			return func(s *Server, w http.ResponseWriter, r *http.Request) { h(s, w, r, r.URL.Query()) }
		}
	case http.MethodPost:
		if h, ok := postRoutes[path]; ok {
			return h
		}
	}
	return nil
}

var apiRouteTable = func() []apiRoute {
	out := make([]apiRoute, 0, len(apiRouteSpecs))
	for _, rt := range apiRouteSpecs {
		rt.Handler = resolveRouteHandler(rt.Method, rt.Path)
		out = append(out, rt)
	}
	return out
}()

var apiRouteIndex = func() map[string]apiRoute {
	m := make(map[string]apiRoute, len(apiRouteTable))
	for _, rt := range apiRouteTable {
		m[rt.Method+" "+rt.Path] = rt
	}
	return m
}()

func lookupAPIRoute(method, path string) (apiRoute, bool) {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	rt, ok := apiRouteIndex[method+" "+path]
	return rt, ok
}

func isPublicAPIRoute(method, path string) bool {
	rt, ok := lookupAPIRoute(method, path)
	return ok && rt.Public
}

// routePermission returns the permission required for r. It is driven by
// apiRouteTable; unknown routes fall back to the legacy defaults.
func (s *Server) routePermission(r *http.Request) string {
	m := r.Method
	if m == http.MethodHead {
		m = http.MethodGet
	}
	p := r.URL.Path
	if rt, ok := lookupAPIRoute(m, p); ok {
		return rt.Perm
	}
	for _, pre := range apiRoutePrefixes {
		if strings.HasPrefix(p, pre.Prefix) {
			return pre.Perm
		}
	}
	if m == http.MethodGet {
		return permLibraryView
	}
	return permMetadataEdit
}

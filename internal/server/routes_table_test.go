package server

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

func TestAPIRouteTablePermissionsValid(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range apiRouteTable {
		key := rt.Method + " " + rt.Path
		if seen[key] {
			t.Fatalf("duplicate route entry: %s", key)
		}
		seen[key] = true
		if rt.Method != http.MethodGet && rt.Method != http.MethodPost {
			t.Fatalf("route %s has unsupported method %q", rt.Path, rt.Method)
		}
		if !strings.HasPrefix(rt.Path, "/api/") && rt.Path != "/healthz" && rt.Path != "/img" {
			t.Fatalf("route %q is not an API path", rt.Path)
		}
		if rt.Public {
			if rt.Perm != "" {
				t.Fatalf("public route %s must not require permission, got %q", key, rt.Perm)
			}
			continue
		}
		if rt.Perm == "" {
			if rt.Path != "/api/me/password" {
				t.Fatalf("authenticated route %s has no permission", key)
			}
			continue
		}
		valid := false
		for _, p := range allPermissions {
			if p == rt.Perm {
				valid = true
			}
		}
		if !valid {
			t.Fatalf("route %s uses unknown permission %q", key, rt.Perm)
		}
	}
}

func TestPublicAPIRoutesAreMinimal(t *testing.T) {
	var got []string
	for _, rt := range apiRouteTable {
		if rt.Public {
			got = append(got, rt.Method+" "+rt.Path)
		}
	}
	sort.Strings(got)
	want := []string{
		"GET /api/logout",
		"GET /api/me",
		"GET /api/webhook/inbound",
		"GET /healthz",
		"POST /api/login",
		"POST /api/logout",
		"POST /api/webhook/inbound",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("public routes = %v, want %v", got, want)
	}
}

// TestAPIRouteTableCoversHandlers verifies the dispatch registry has a
// handler for every declared route, and that no handler map entry is missing
// from the registry (fail-closed: unknown paths return 404).
func TestAPIRouteTableCoversHandlers(t *testing.T) {
	for _, rt := range apiRouteTable {
		if rt.Handler == nil {
			t.Errorf("%s %s has no handler", rt.Method, rt.Path)
		}
	}
	for path := range getRoutesEarly {
		if !strings.HasPrefix(path, "/api/") && path != "/healthz" && path != "/img" {
			continue
		}
		rt, ok := lookupAPIRoute(http.MethodGet, path)
		if !ok || rt.Handler == nil {
			t.Errorf("getRoutesEarly handles GET %s but registry has no handler", path)
		}
	}
	for path := range getRoutesMain {
		if strings.HasPrefix(path, "/static/") {
			continue
		}
		rt, ok := lookupAPIRoute(http.MethodGet, path)
		if !ok || rt.Handler == nil {
			t.Errorf("getRoutesMain handles GET %s but registry has no handler", path)
		}
	}
	for path := range postRoutes {
		rt, ok := lookupAPIRoute(http.MethodPost, path)
		if !ok || rt.Handler == nil {
			t.Errorf("postRoutes handles POST %s but registry has no handler", path)
		}
	}
	hasAdminPrefix := false
	for _, pre := range apiRoutePrefixes {
		if pre.Prefix == "/api/admin/" {
			hasAdminPrefix = true
		}
	}
	if !hasAdminPrefix {
		t.Fatal("missing /api/admin/ prefix rule")
	}
}

func TestRoutePermissionFromTable(t *testing.T) {
	s := &Server{}
	cases := []struct {
		method, path, want string
	}{
		{"GET", "/api/logs", permLogsView},
		{"GET", "/api/libs", permLibraryView},
		{"POST", "/api/libs", permLibraryManage},
		{"POST", "/api/catalog/rescan", permLibraryScan},
		{"GET", "/api/emby/play", permLibraryPlay},
		{"POST", "/api/emby/action", permLibraryView},
		{"POST", "/api/me/password", ""},
		{"GET", "/api/admin/audit", permLogsView},
		{"GET", "/api/admin/libraries", permLibraryManage},
		{"PATCH", "/api/admin/users/u1", permUserManage},
		{"GET", "/api/admin/roles", permUserManage},
		{"GET", "/api/gaps/stats", permLibraryView},
		{"GET", "/api/does-not-exist", permLibraryView},
		{"POST", "/api/does-not-exist", permMetadataEdit},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, nil)
		if got := s.routePermission(r); got != c.want {
			t.Errorf("%s %s perm = %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

func TestUnknownAPIRouteFailsClosed(t *testing.T) {
	srv := New(Config{DataDir: t.TempDir(), Host: "127.0.0.1"})
	t.Cleanup(srv.Close)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "/api/does-not-exist", nil)
		rr := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s unknown API = %d, want 404", method, rr.Code)
		}
	}
}

func TestRequestIDHeader(t *testing.T) {
	srv := New(Config{DataDir: t.TempDir(), Host: "127.0.0.1"})
	t.Cleanup(srv.Close)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("healthz status = %d", rr.Code)
	}
	if rid := rr.Header().Get("X-Request-Id"); len(rid) != 16 {
		t.Fatalf("X-Request-Id = %q, want 16 hex chars", rid)
	}
}

package server

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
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

// TestAPIRouteTableCoversHandlers parses routes.go and fails when a handled
// /api path is missing from apiRouteTable, so the auth/permission table and
// the handler switches cannot drift apart silently.
func TestAPIRouteTableCoversHandlers(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "routes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	check := func(funcName, method string) {
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			fn, ok := n.(*ast.FuncDecl)
			if !ok || fn.Name.Name != funcName {
				return true
			}
			found = true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				cc, ok := n.(*ast.CaseClause)
				if !ok {
					return true
				}
				for _, e := range cc.List {
					bl, ok := e.(*ast.BasicLit)
					if !ok || bl.Kind != token.STRING {
						continue
					}
					p, err := strconv.Unquote(bl.Value)
					if err != nil {
						continue
					}
					if !strings.HasPrefix(p, "/api/") && p != "/healthz" && p != "/img" {
						continue
					}
					if strings.HasPrefix(p, "/api/admin/") {
						continue
					}
					if _, ok := lookupAPIRoute(method, p); !ok {
						t.Errorf("%s handles %s %s but apiRouteTable has no entry", funcName, method, p)
					}
				}
				return true
			})
			return false
		})
		if !found {
			t.Fatalf("function %s not found in routes.go", funcName)
		}
	}
	check("handleGet", http.MethodGet)
	check("handlePost", http.MethodPost)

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
		{"GET", "/api/catalog/rescan", permLibraryView},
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

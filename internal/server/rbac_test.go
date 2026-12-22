package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mma/internal/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func newRBACTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	rootA := filepath.Join(dir, "libA")
	rootB := filepath.Join(dir, "libB")
	writeTestFile(t, filepath.Join(rootA, "剧A", "S01E01.mp4"), "a")
	writeTestFile(t, filepath.Join(rootA, "剧A", "tvshow.nfo"), `<tvshow><title>剧A</title></tvshow>`)
	writeTestFile(t, filepath.Join(rootB, "剧B", "S01E01.mp4"), "b")
	writeTestFile(t, filepath.Join(rootB, "剧B", "tvshow.nfo"), `<tvshow><title>剧B</title></tvshow>`)
	cfgPath := filepath.Join(dir, "mma.yaml")
	cfgYAML := fmt.Sprintf(`server:
  host: 127.0.0.1
  port: 19333
auth:
  user: admin
  pass: secret-pass
storage:
  data_dir: %q
  catalog_db: %q
catalog:
  enabled: true
  watch: false
  skip_scan: false
libraries:
  - name: 库A
    source: folder
    path: %q
  - name: 库B
    source: folder
    path: %q
`, filepath.Join(dir, "data"), filepath.Join(dir, "data", "mma_catalog.db"), rootA, rootB)
	writeTestFile(t, cfgPath, cfgYAML)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	srv := New(cfg)
	srv.StartCatalog()
	if !srv.WaitCatalogReady(10 * time.Second) {
		t.Fatal("catalog bootstrap timed out")
	}
	t.Cleanup(srv.Close)
	return srv
}

type rbacClient struct {
	t     *testing.T
	ts    *httptest.Server
	cooki *http.Cookie
}

func (c *rbacClient) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, c.ts.URL+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cooki != nil {
		req.AddCookie(c.cooki)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (c *rbacClient) login(user, pass string) int {
	c.t.Helper()
	b, _ := json.Marshal(map[string]string{"user": user, "pass": pass})
	resp, err := http.Post(c.ts.URL+"/api/login", "application/json", bytes.NewReader(b))
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	for _, ck := range resp.Cookies() {
		if ck.Name == authCookieName {
			c.cooki = ck
		}
	}
	return resp.StatusCode
}

func TestRBACLibraryACLAndOwnerProtection(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	owner := &rbacClient{t: t, ts: ts}
	if code := owner.login("admin", "secret-pass"); code != 200 {
		t.Fatalf("owner login = %d", code)
	}
	code, libsResp := owner.do("GET", "/api/admin/libraries", nil)
	if code != 200 {
		t.Fatalf("admin libraries = %d %v", code, libsResp)
	}
	rawLibs, _ := libsResp["libraries"].([]any)
	if len(rawLibs) != 2 {
		t.Fatalf("expected 2 libraries, got %#v", libsResp)
	}
	var libAID, libBID string
	for _, x := range rawLibs {
		m := x.(map[string]any)
		if m["name"] == "库A" {
			libAID = store.PyStr(m["public_id"])
		}
		if m["name"] == "库B" {
			libBID = store.PyStr(m["public_id"])
		}
	}
	if libAID == "" || libBID == "" {
		t.Fatalf("missing library public ids: %#v", rawLibs)
	}

	// Owner cannot be demoted or deleted.
	_, me := owner.do("GET", "/api/me", nil)
	ownerID := store.PyStr(me["id"])
	if code, _ := owner.do("PATCH", "/api/admin/users/"+ownerID, map[string]any{"role_id": "user"}); code != 400 {
		t.Fatalf("demote owner = %d, want 400", code)
	}
	if code, _ := owner.do("DELETE", "/api/admin/users/"+ownerID, nil); code != 400 {
		t.Fatalf("delete owner = %d, want 400", code)
	}

	code, created := owner.do("POST", "/api/admin/users", map[string]any{
		"username": "alice", "password": "alice-pass", "role_id": "user",
	})
	if code != 200 {
		t.Fatalf("create alice = %d %v", code, created)
	}
	aliceID := store.PyStr(created["user"].(map[string]any)["id"])
	if aliceID == "" {
		t.Fatalf("no alice id: %#v", created)
	}
	code, grant := owner.do("PUT", "/api/admin/users/"+aliceID+"/libraries", map[string]any{
		"libraries": []map[string]any{{"library_public_id": libAID, "can_view": true, "can_play": true}},
	})
	if code != 200 {
		t.Fatalf("grant libs = %d %v", code, grant)
	}

	alice := &rbacClient{t: t, ts: ts}
	if code := alice.login("alice", "wrong"); code != 401 {
		t.Fatalf("alice bad login = %d", code)
	}
	if code := alice.login("alice", "alice-pass"); code != 200 {
		t.Fatalf("alice login = %d", code)
	}

	// Visible libraries are filtered.
	code, vis := alice.do("GET", "/api/libs", nil)
	if code != 200 {
		t.Fatalf("alice libs = %d %v", code, vis)
	}
	vl, _ := vis["libraries"].([]any)
	if len(vl) != 1 || vl[0].(map[string]any)["name"] != "库A" {
		t.Fatalf("alice visible libs = %#v", vis)
	}

	// Catalog listing only shows authorized library.
	code, pageA := alice.do("GET", "/api/catalog/items?size=60", nil)
	if code != 200 {
		t.Fatalf("alice items = %d %v", code, pageA)
	}
	items, _ := pageA["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("alice items should be 1, got %#v", pageA)
	}
	itemA := items[0].(map[string]any)
	if itemA["lib"] != "库A" {
		t.Fatalf("alice sees wrong item: %#v", itemA)
	}
	code, pageB := alice.do("GET", "/api/catalog/items?lib="+store.PyQuote("库B", "")+"&size=60", nil)
	if code != 200 || int(pageB["total"].(float64)) != 0 {
		t.Fatalf("alice libB items = %d %#v", code, pageB)
	}

	// Find libB item id directly in DB.
	itB := srv.catItemByPublic(store.PyStr(itemA["id"]))
	if itB == nil {
		t.Fatal("itemA lookup failed")
	}
	var itemBID string
	if err := srv.cat.db.QueryRow(`select i.public_id from item i join library l on l.id=i.library_id where l.name='库B' and i.deleted_at=0 limit 1`).Scan(&itemBID); err != nil {
		t.Fatalf("find itemB: %v", err)
	}

	// Unauthorized item detail, play and stream must be denied.
	if code, _ := alice.do("GET", "/api/emby/detail?id="+itemBID, nil); code != 403 {
		t.Fatalf("alice detail libB = %d, want 403", code)
	}
	if code, _ := alice.do("GET", "/api/emby/play?id="+itemBID, nil); code != 403 {
		t.Fatalf("alice play libB = %d, want 403", code)
	}
	if code, _ := alice.do("GET", "/api/stream?id="+itemBID, nil); code != 403 {
		t.Fatalf("alice stream libB = %d, want 403", code)
	}
	if code, _ := alice.do("GET", "/api/emby/detail?id="+store.PyStr(itemA["id"]), nil); code != 200 {
		t.Fatalf("alice detail libA = %d, want 200", code)
	}

	// User cannot reach admin APIs.
	if code, _ := alice.do("GET", "/api/admin/users", nil); code != 403 {
		t.Fatalf("alice admin users = %d, want 403", code)
	}

	// Owner sees both libraries.
	code, ownerPage := owner.do("GET", "/api/catalog/items?size=60", nil)
	if code != 200 || len(ownerPage["items"].([]any)) != 2 {
		t.Fatalf("owner items = %d %#v", code, ownerPage)
	}

	// Disabling alice revokes her sessions.
	if code, _ := owner.do("PATCH", "/api/admin/users/"+aliceID, map[string]any{"enabled": false}); code != 200 {
		t.Fatalf("disable alice = %d", code)
	}
	if code, _ := alice.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("alice after disable = %d, want 401", code)
	}

	// Admin boundary: admin manages regular users only, never owner/other admins.
	code, createdAdmin := owner.do("POST", "/api/admin/users", map[string]any{
		"username": "bob", "password": "bob-pass", "role_id": "admin",
	})
	if code != 200 {
		t.Fatalf("create bob admin = %d %v", code, createdAdmin)
	}
	bob := &rbacClient{t: t, ts: ts}
	if code := bob.login("bob", "bob-pass"); code != 200 {
		t.Fatalf("bob login = %d", code)
	}
	if code, _ := bob.do("POST", "/api/admin/users", map[string]any{"username": "carol", "password": "carol-pass", "role_id": "admin"}); code != 403 {
		t.Fatalf("admin create admin = %d, want 403", code)
	}
	if code, _ := bob.do("POST", "/api/admin/users", map[string]any{"username": "carol", "password": "carol-pass", "role_id": "user"}); code != 200 {
		t.Fatalf("admin create user = %d, want 200", code)
	}
	if code, _ := bob.do("PATCH", "/api/admin/users/"+ownerID, map[string]any{"display_name": "x"}); code != 403 {
		t.Fatalf("admin patch owner = %d, want 403", code)
	}
	if code, _ := bob.do("DELETE", "/api/admin/users/"+ownerID, nil); code != 403 {
		t.Fatalf("admin delete owner = %d, want 403", code)
	}
	if code, _ := bob.do("PUT", "/api/admin/roles/user/permissions", map[string]any{"permissions": []string{"library.view"}}); code != 403 {
		t.Fatalf("admin change role permissions = %d, want 403", code)
	}
	// Owner can still promote/change roles and manage permissions.
	if code, _ := owner.do("PUT", "/api/admin/roles/user/permissions", map[string]any{"permissions": []string{"library.view", "library.play", "emby.access"}}); code != 200 {
		t.Fatalf("owner change role permissions = %d, want 200", code)
	}
	if code, _ := owner.do("PUT", "/api/admin/roles/admin/permissions", map[string]any{"permissions": []string{"library.view", "system.settings"}}); code != 200 {
		t.Fatalf("owner change admin role permissions = %d, want 200", code)
	}
}

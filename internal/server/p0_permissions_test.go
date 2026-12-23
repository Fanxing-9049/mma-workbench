package server

import (
	"net/http/httptest"
	"testing"

	"mma/internal/store"
)

func TestEmbyActionPermissionSplitAndRescanPostOnly(t *testing.T) {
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
	var libAID string
	for _, x := range libsResp["libraries"].([]any) {
		m := x.(map[string]any)
		if m["name"] == "库A" {
			libAID = store.PyStr(m["public_id"])
		}
	}
	if libAID == "" {
		t.Fatal("missing libA public id")
	}
	code, created := owner.do("POST", "/api/admin/users", map[string]any{
		"username": "alice", "password": "alice-pass", "role_id": "user",
	})
	if code != 200 {
		t.Fatalf("create alice = %d %v", code, created)
	}
	aliceID := store.PyStr(created["user"].(map[string]any)["id"])
	code, grant := owner.do("PUT", "/api/admin/users/"+aliceID+"/libraries", map[string]any{
		"libraries": []map[string]any{{"library_public_id": libAID, "can_view": true, "can_play": true}},
	})
	if code != 200 {
		t.Fatalf("grant libs = %d %v", code, grant)
	}

	alice := &rbacClient{t: t, ts: ts}
	if code := alice.login("alice", "alice-pass"); code != 200 {
		t.Fatalf("alice login = %d", code)
	}
	code, pageA := alice.do("GET", "/api/catalog/items?size=60", nil)
	if code != 200 || len(pageA["items"].([]any)) != 1 {
		t.Fatalf("alice items = %d %#v", code, pageA)
	}
	itemA := store.PyStr(pageA["items"].([]any)[0].(map[string]any)["id"])

	// Viewer-safe action still works for a regular user.
	if code, resp := alice.do("POST", "/api/emby/action", map[string]any{"id": itemA, "action": "favorite"}); code != 200 {
		t.Fatalf("alice favorite = %d %v", code, resp)
	}
	// Admin metadata actions are rejected for a regular user.
	for _, act := range []string{"refresh", "nfo_push", "mdc_add", "mdc_restart", "unknown"} {
		code, resp := alice.do("POST", "/api/emby/action", map[string]any{"id": itemA, "action": act})
		if code != 403 || store.PyStr(resp["permission"]) != permMetadataEdit {
			t.Fatalf("alice action %s = %d %v, want 403 metadata.edit", act, code, resp)
		}
	}
	// Owner reaches the handler (MDC disabled / unknown action => 400, not 403).
	if code, resp := owner.do("POST", "/api/emby/action", map[string]any{"id": itemA, "action": "unknown"}); code != 400 {
		t.Fatalf("owner unknown action = %d %v, want 400", code, resp)
	}

	// Rescan is POST-only and requires library.scan.
	if code, _ := alice.do("POST", "/api/catalog/rescan?item="+itemA, nil); code != 403 {
		t.Fatalf("alice rescan POST = %d, want 403", code)
	}
	if code, _ := alice.do("GET", "/api/catalog/rescan?item="+itemA, nil); code != 404 {
		t.Fatalf("alice rescan GET = %d, want 404", code)
	}
	if code, _ := owner.do("GET", "/api/catalog/rescan?item="+itemA, nil); code != 404 {
		t.Fatalf("owner rescan GET = %d, want 404", code)
	}
}

package admin

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"mma/internal/catalog"
	"mma/internal/rbac"
	"mma/internal/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestAdminUsersFlow(t *testing.T) {
	db, err := store.OpenRW(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(rbac.Schema); err != nil {
		t.Fatal(err)
	}
	rbac.Seed(db)
	ownerID, err := rbac.EnsureOwner(db, "admin", "pw-123456")
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := rbac.UserByID(db, ownerID)
	audits := 0
	h := New(Deps{
		StateDB:                      func() *sql.DB { return db },
		CurrentUser:                  func(r *http.Request) *rbac.User { return owner },
		Audit:                        func(r *http.Request, a *rbac.User, action, tt, tid, detail string) { audits++ },
		CatalogLibraryName:           func(pid string) string { return "lib-" + pid },
		CatalogLibraryRefs:           func(withItems bool) []catalog.LibRef { return []catalog.LibRef{{PublicID: "p1", Name: "Lib1"}} },
		CatalogLibraryPublicIDByName: func(name string) string { return "p1" },
	})
	do := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		rec := httptest.NewRecorder()
		h.ServeAdmin(rec, req)
		return rec
	}
	rec := do("POST", "/api/admin/users", map[string]any{"username": "alice", "password": "pw-alice", "role": "user"})
	if rec.Code != 200 {
		t.Fatalf("create code=%d body=%s", rec.Code, rec.Body.String())
	}
	var cr map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &cr)
	user := cr["user"].(map[string]any)
	uid := user["id"].(string)
	if uid == "" || user["username"] != "alice" {
		t.Fatalf("created=%v", user)
	}
	rec = do("PUT", "/api/admin/users/"+uid+"/libraries", map[string]any{"libraries": []any{map[string]any{"library_public_id": "p1", "can_view": true, "can_play": true}}})
	if rec.Code != 200 {
		t.Fatalf("libs code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = do("GET", "/api/admin/users/"+uid+"/libraries", nil)
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte(`"can_play":true`)) {
		t.Fatalf("get libs=%s", rec.Body.String())
	}
	rec = do("PATCH", "/api/admin/users/"+uid, map[string]any{"display_name": "Alice2", "max_devices": 4})
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("Alice2")) {
		t.Fatalf("patch=%d %s", rec.Code, rec.Body.String())
	}
	rec = do("GET", "/api/admin/roles", nil)
	if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("library.view")) {
		t.Fatalf("roles=%d %s", rec.Code, rec.Body.String())
	}
	rec = do("DELETE", "/api/admin/users/"+uid, nil)
	if rec.Code != 200 {
		t.Fatalf("delete=%d %s", rec.Code, rec.Body.String())
	}
	if audits == 0 {
		t.Fatal("no audit calls")
	}
}

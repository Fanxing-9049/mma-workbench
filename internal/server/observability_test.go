package server

import (
	"net/http/httptest"
	"testing"
)

func TestPprofRequiresSystemSettings(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	anon := &rbacClient{t: t, ts: ts}
	if code, _ := anon.do("GET", "/debug/pprof/", nil); code != 401 {
		t.Fatalf("anonymous pprof = %d, want 401", code)
	}

	owner := &rbacClient{t: t, ts: ts}
	if code := owner.login("admin", "secret-pass"); code != 200 {
		t.Fatalf("owner login = %d", code)
	}
	if code, body := owner.do("GET", "/debug/pprof/", nil); code != 200 {
		t.Fatalf("owner pprof = %d %v", code, body)
	}
	code, created := owner.do("POST", "/api/admin/users", map[string]any{
		"username": "alice", "password": "alice-pass", "role_id": "user",
	})
	if code != 200 {
		t.Fatalf("create alice = %d %v", code, created)
	}
	alice := &rbacClient{t: t, ts: ts}
	if code := alice.login("alice", "alice-pass"); code != 200 {
		t.Fatalf("alice login = %d", code)
	}
	if code, _ := alice.do("GET", "/debug/pprof/", nil); code != 403 {
		t.Fatalf("user pprof = %d, want 403", code)
	}
}

package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMetricsRequiresSystemSettings(t *testing.T) {
	srv := newRBACTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	anon := &rbacClient{t: t, ts: ts}
	if code, _ := anon.do("GET", "/api/metrics", nil); code != 401 {
		t.Fatalf("anonymous metrics = %d, want 401", code)
	}

	owner := &rbacClient{t: t, ts: ts}
	if code := owner.login("admin", "secret-pass"); code != 200 {
		t.Fatalf("owner login = %d", code)
	}
	if code, _ := owner.do("GET", "/healthz", nil); code != 200 {
		t.Fatalf("healthz = %d", code)
	}
	code, body := owner.do("GET", "/api/metrics", nil)
	if code != 200 {
		t.Fatalf("owner metrics = %d %v", code, body)
	}
	for _, key := range []string{"uptime_sec", "goroutines", "requests_total", "status_2xx", "mem_alloc_bytes", "cache_generation"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("metrics missing %q: %v", key, body)
		}
	}
	if total, _ := body["requests_total"].(float64); total < 2 {
		t.Fatalf("requests_total = %v, want >= 2", body["requests_total"])
	}
	routes, _ := body["routes"].(map[string]any)
	if _, ok := routes["GET /healthz"]; !ok {
		t.Fatalf("routes missing GET /healthz: %v", routes)
	}
}

func TestMetricRouteKeyNormalizes(t *testing.T) {
	cases := map[string]string{
		"GET /healthz":            "GET /healthz",
		"HEAD /healthz":           "GET /healthz",
		"GET /api/gaps/whatever":  "GET /api/gaps/*",
		"POST /api/admin/users/7": "POST /api/admin/users*",
		"GET /static/nope.js":     "GET /static/*",
		"GET /unknown/path":       "GET other",
	}
	for in, want := range cases {
		parts := strings.SplitN(in, " ", 2)
		if got := metricRouteKey(parts[0], parts[1]); got != want {
			t.Errorf("metricRouteKey(%q) = %q, want %q", in, got, want)
		}
	}
}

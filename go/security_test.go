package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestEmbyStreamProxy(t *testing.T) {
	var gotPath, gotQuery, gotRange string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotRange = r.Header.Get("Range")
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 0-3/10")
		w.Header().Set("Accept-Ranges", "bytes")
		w.WriteHeader(206)
		_, _ = w.Write([]byte("abcd"))
	}))
	defer up.Close()
	oldURL := EmbyURL
	EmbyURL = up.URL
	defer func() { EmbyURL = oldURL }()
	embyTokMu.Lock()
	oldV, oldAt := embyTok.v, embyTok.at
	embyTok.v, embyTok.at = "SECRETTOKEN", time.Now()
	embyTokMu.Unlock()
	defer func() {
		embyTokMu.Lock()
		embyTok.v, embyTok.at = oldV, oldAt
		embyTokMu.Unlock()
	}()
	req := httptest.NewRequest("GET", "/api/emby/stream?id=00000000000000000000000000000000&msid=ms1", nil)
	req.Header.Set("Range", "bytes=0-3")
	rr := httptest.NewRecorder()
	handleEmbyStream(rr, req)
	if rr.Code != 206 {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	if rr.Body.String() != "abcd" {
		t.Fatalf("body=%q", rr.Body.String())
	}
	if rr.Header().Get("Location") != "" || strings.Contains(rr.Header().Get("Location"), "api_key") {
		t.Fatalf("leaked Location=%q", rr.Header().Get("Location"))
	}
	if gotRange != "bytes=0-3" {
		t.Fatalf("range=%q", gotRange)
	}
	if !strings.Contains(gotPath, "/Videos/00000000000000000000000000000000/stream") {
		t.Fatalf("path=%q", gotPath)
	}
	if !strings.Contains(gotQuery, "api_key=SECRETTOKEN") {
		t.Fatalf("query=%q", gotQuery)
	}
}

func TestPathTraversalBlocked(t *testing.T) {
	for _, p := range []string{"/data/../../etc", "/data/../etc", "/av1/../../etc", "/etc"} {
		if disp, host := displayToHost(p); host != "" && host != "/" {
			t.Fatalf("traversal %q -> %q %q", p, disp, host)
		}
	}
	if _, host := displayToHost("/mnt"); host != "/mnt" {
		t.Fatalf("vol1 -> %q", host)
	}
}

func TestProxyHostAllowed(t *testing.T) {
	old := PSURL
	PSURL = "http://127.0.0.1:8080"
	defer func() { PSURL = old }()
	allow := []string{
		"http://127.0.0.1:8080/api/strm302/redirect?pickcode=x",
		"http://localhost:8080/api/strm302/redirect?pickcode=x",
		"https://cdnfhnfile.115cdn.net/x",
	}
	for _, s := range allow {
		u, _ := url.Parse(s)
		if !proxyHostAllowed(u) {
			t.Fatalf("should allow %s", s)
		}
	}
	deny := []string{
		"http://127.0.0.1:9212/api/strm302/x",
		"http://172.21.0.2:9207/api/strm302/x",
		"http://10.0.0.5:8080/api/strm302/x",
		"http://169.254.169.254/latest/meta-data/",
	}
	for _, s := range deny {
		u, _ := url.Parse(s)
		if proxyHostAllowed(u) {
			t.Fatalf("should deny %s", s)
		}
	}
}

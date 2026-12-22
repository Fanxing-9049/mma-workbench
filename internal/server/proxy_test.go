package server

import (
	"bytes"
	"io"
	"mma/internal/store"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestEmbyMediaProxy(t *testing.T) {
	e := newTestEnv(t, true)
	strmURL := e.up.srv.URL + "/api/strm302/play?pickcode=abc123"

	// 1) strm302 -> CDN with Range passthrough
	resp, body := e.getWithHeaders("/api/emby/media?u="+store.PyQuote(strmURL, ""), map[string]string{"Range": "bytes=0-15"})
	if resp.StatusCode != 206 {
		t.Fatalf("proxy status=%d body=%s", resp.StatusCode, body)
	}
	if !bytes.Equal(body, e.up.cdnBytes[:16]) {
		t.Fatalf("proxy body mismatch: %q", body)
	}
	if resp.Header.Get("Content-Range") != "bytes 0-15/1024" || resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("proxy headers: %v", resp.Header)
	}
	if resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("octet-stream should be replaced by mp4: %q", resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Cache-Control") != "private, max-age=300" {
		t.Fatalf("cache-control: %q", resp.Header.Get("Cache-Control"))
	}
	// upstream saw the curl UA on both strm302 and CDN, and forwarded Range
	reqs := e.up.takeReqs()
	var sawStrm, sawCDN bool
	for _, r := range reqs {
		if strings.HasPrefix(r.Path, "/api/strm302/") {
			sawStrm = true
			if r.UA != cdnUA {
				t.Fatalf("strm302 UA=%q", r.UA)
			}
		}
		if r.Path == "/cdn/file.mp4" {
			sawCDN = true
			if r.UA != cdnUA || r.Range != "bytes=0-15" {
				t.Fatalf("cdn request: %+v", r)
			}
		}
	}
	if !sawStrm || !sawCDN {
		t.Fatalf("missing upstream requests: %+v", reqs)
	}

	// 2) location is cached per pickcode (90s) -> second call must not hit strm302 again
	resp, body = e.getWithHeaders("/api/emby/media?u="+store.PyQuote(strmURL, ""), nil)
	if resp.StatusCode != 200 || len(body) != 1024 {
		t.Fatalf("proxy second: %d len=%d", resp.StatusCode, len(body))
	}
	for _, r := range e.up.takeReqs() {
		if strings.HasPrefix(r.Path, "/api/strm302/") {
			t.Fatalf("strm302 should have been cached, saw %+v", r)
		}
	}

	// 3) stale CDN token (403) -> force refresh strm302 and retry
	badURL := e.up.srv.URL + "/api/strm302/play?pickcode=badpick"
	resp, body = e.getWithHeaders("/api/emby/media?u="+store.PyQuote(badURL, ""), nil)
	if resp.StatusCode != 200 || len(body) != 1024 {
		t.Fatalf("badpick retry: %d len=%d body=%q", resp.StatusCode, len(body), body)
	}
	strmCalls := 0
	for _, r := range e.up.takeReqs() {
		if strings.HasPrefix(r.Path, "/api/strm302/") {
			strmCalls++
		}
	}
	if strmCalls != 2 {
		t.Fatalf("expected 2 strm302 calls (initial + forced refresh), got %d", strmCalls)
	}

	// 4) direct CDN url (not strm302)
	resp, body = e.getWithHeaders("/api/emby/media?u="+store.PyQuote(e.up.srv.URL+"/cdn/file.mp4", ""), nil)
	if resp.StatusCode != 200 || len(body) != 1024 {
		t.Fatalf("direct cdn: %d len=%d", resp.StatusCode, len(body))
	}

	// 5) bad scheme / invalid url
	if code, _ := e.get("/api/emby/media?u=" + store.PyQuote("file:///etc/passwd", "")); code != 400 {
		t.Fatalf("bad scheme: %d", code)
	}
	if code, _ := e.get("/api/emby/media?u=" + store.PyQuote("ftp://x/y", "")); code != 400 {
		t.Fatalf("bad scheme ftp: %d", code)
	}

	// 6) PROXY_ALLOW host allowlist
	e.srv.cfg.ProxyAllow = map[string]bool{"allowed.example": true}
	if code, r := e.getJSON("/api/emby/media?u=" + store.PyQuote(strmURL, "")); code != 400 || r["error"] != "host not allowed" {
		t.Fatalf("proxy allow: %d %v", code, r)
	}
	e.srv.cfg.ProxyAllow = map[string]bool{}
}

func TestStrm302LocationCachedEviction(t *testing.T) {
	e := newTestEnv(t, true)
	// fill cache beyond 64 entries; ensure eviction works and cache stays bounded
	for i := 0; i < 70; i++ {
		u := e.up.srv.URL + "/api/strm302/play?pickcode=p" + strconv.Itoa(i)
		loc := e.srv.strm302LocationCached(u, false, 2000000000)
		if !strings.HasPrefix(loc, "http://") || !strings.HasSuffix(loc, "/cdn/file.mp4") {
			t.Fatalf("loc %d: %q", i, loc)
		}
	}
	e.srv.cdnC.mu.Lock()
	n := len(e.srv.cdnC.m)
	e.srv.cdnC.mu.Unlock()
	if n > 64 {
		t.Fatalf("cdn cache grew to %d", n)
	}
	// force=true bypasses cache
	e.up.takeReqs()
	u := e.up.srv.URL + "/api/strm302/play?pickcode=forced"
	e.srv.strm302LocationCached(u, false, 2000000000)
	e.srv.strm302LocationCached(u, true, 2000000000)
	calls := 0
	for _, r := range e.up.takeReqs() {
		if strings.HasPrefix(r.Path, "/api/strm302/") {
			calls++
		}
	}
	if calls != 2 {
		t.Fatalf("expected 2 strm302 calls, got %d", calls)
	}
}

func TestEmbyMediaProxyBlocksLoopback(t *testing.T) {
	e := newTestEnv(t, true)
	e.srv.allowLoopbackProxy = false
	// loopback/private targets are refused outright (SSRF guard)
	code, r := e.getJSON("/api/emby/media?u=" + store.PyQuote("http://127.0.0.1:1/nope", ""))
	if code != 403 || r["error"] == nil {
		t.Fatalf("loopback proxy: %d %v", code, r)
	}
}

func TestEmbyPublicBase(t *testing.T) {
	e := newTestEnv(t, true)
	// default loopback EmbyURL -> request host + Emby port
	req, _ := http.NewRequest("GET", "http://192.168.1.50:9212/api/emby/stream?id=aaaa0001", nil)
	base := e.srv.embyPublicBase(req)
	pu, _ := url.Parse(e.cfg.EmbyURL)
	if base != "http://192.168.1.50:"+pu.Port() {
		t.Fatalf("public base loopback: %q", base)
	}
	// explicit non-loopback EmbyURL is used as-is
	e.srv.cfg.EmbyURL = "http://emby.lan:8096/"
	if got := e.srv.embyPublicBase(req); got != "http://emby.lan:8096" {
		t.Fatalf("public base explicit: %q", got)
	}
	// body must be closed by caller in tests; nothing else to do
	_ = io.Discard
}

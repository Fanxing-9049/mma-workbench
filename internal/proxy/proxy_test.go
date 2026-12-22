package proxy

import (
	"context"
	"net/http"
	"testing"
	"time"
)

type memCache struct {
	m    map[string]string
	gets int
	puts int
}

func (c *memCache) Get(k string) (string, bool) { c.gets++; v, ok := c.m[k]; return v, ok }
func (c *memCache) Put(k, v string)             { c.puts++; c.m[k] = v }

func TestDirectUAOK(t *testing.T) {
	yes := []string{"Mozilla/5.0 Chrome/130.0.0.0 Safari/537.36", "curl/7.88.1", "VLC/3.0.20 LibVLC/3.0.20"}
	no := []string{"Mozilla/5.0 Chrome/131.0.0.0", "Mozilla/5.0 Firefox/120.0", "Emby/4.8.0", ""}
	for _, ua := range yes {
		if !DirectUAOK(ua) {
			t.Fatalf("DirectUAOK(%q) = false", ua)
		}
	}
	for _, ua := range no {
		if DirectUAOK(ua) {
			t.Fatalf("DirectUAOK(%q) = true", ua)
		}
	}
}

func TestLocationCachedByPickcode(t *testing.T) {
	cache := &memCache{m: map[string]string{}}
	var calls int
	var gotUA string
	s := New(Deps{
		Cache:     cache,
		UserAgent: "curl/7.88.1",
		Fetch: func(ctx context.Context, target string, hdr map[string]string, timeout time.Duration) (int, http.Header, error) {
			calls++
			gotUA = hdr["User-Agent"]
			h := http.Header{}
			h.Set("Location", "https://cdn.example/video.mp4")
			return 302, h, nil
		},
	})
	u := "http://lan:8080/api/strm302?pickcode=abc&other=1"
	loc := s.LocationCachedCtx(context.Background(), u, false, time.Second)
	if loc != "https://cdn.example/video.mp4" || calls != 1 || gotUA != "curl/7.88.1" {
		t.Fatalf("first loc=%q calls=%d ua=%q", loc, calls, gotUA)
	}
	loc = s.LocationCachedCtx(context.Background(), u, false, time.Second)
	if loc != "https://cdn.example/video.mp4" || calls != 1 || cache.puts != 1 {
		t.Fatalf("cached loc=%q calls=%d puts=%d", loc, calls, cache.puts)
	}
	_ = s.LocationCachedCtx(context.Background(), u, true, time.Second)
	if calls != 2 {
		t.Fatalf("force refresh calls=%d", calls)
	}
	if got := s.LocationCtx(context.Background(), "not a url", time.Second); got != "" {
		t.Fatalf("bad url loc=%q", got)
	}
}

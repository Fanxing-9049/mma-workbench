package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestEmbyMediaProxyCancelsUpstreamOnClientGone(t *testing.T) {
	started := make(chan struct{})
	upstreamDone := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(upstreamDone)
	}))
	defer up.Close()

	s := New(Config{Host: "127.0.0.1", DataDir: t.TempDir()})
	t.Cleanup(s.Close)
	s.allowLoopbackProxy = true

	ctx, cancel := context.WithCancel(context.Background())
	target := up.URL + "/cdn/slow.mp4"
	req := httptest.NewRequest("GET", "/api/emby/media?u="+url.QueryEscape(target), nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.handleEmbyMedia(rec, req)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream never received request")
	}
	cancel()
	select {
	case <-upstreamDone:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream request was not cancelled after client disconnect")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("proxy handler did not return after cancel")
	}
}

func TestFetchCtxHonoursCancellation(t *testing.T) {
	started := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer up.Close()
	s := New(Config{Host: "127.0.0.1", DataDir: t.TempDir()})
	t.Cleanup(s.Close)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, _, _, err := s.fetchCtx(ctx, "GET", up.URL, nil, nil, 10*time.Second, nil)
		errc <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream never received request")
	}
	cancel()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("fetchCtx returned nil error after cancel")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fetchCtx did not return after cancel")
	}
}

func TestCatalogStopScansIsIdempotent(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	c := srv.ensureCatalog()
	if c.scanStopped() {
		t.Fatal("fresh catalog reports stopped")
	}
	c.stopScans()
	c.stopScans()
	if !c.scanStopped() {
		t.Fatal("catalog not stopped after stopScans")
	}
}

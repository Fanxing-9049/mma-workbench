package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestItemScrapeTMDBOnlyMainstream(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	var pub string
	if err := srv.cat.db.QueryRow("select public_id from item where rel_dir='其他影片' limit 1").Scan(&pub); err != nil {
		t.Fatal(err)
	}
	img := strings.Repeat("x", 5000)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/search/movie"):
			_, _ = w.Write([]byte(`{"results":[{"id":42,"title":"其他影片","release_date":"2025-02-03","overview":"TMDB简介","poster_path":"/p.jpg","backdrop_path":"/b.jpg","vote_count":200}]}`))
		case r.URL.Path == "/movie/42":
			_, _ = w.Write([]byte(`{"id":42,"title":"其他影片","original_title":"Other Movie","overview":"TMDB简介","release_date":"2025-02-03","poster_path":"/p.jpg","backdrop_path":"/b.jpg","runtime":118,"genres":[{"name":"剧情"}],"production_companies":[{"name":"Studio A"}],"credits":{"cast":[{"name":"演员甲"},{"name":"演员乙"}]}}`))
		case strings.HasPrefix(r.URL.Path, "/img/"):
			_, _ = w.Write([]byte(img))
		default:
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	srv.cfg.TmdbAPIKey = "test-key"
	srv.cfg.TmdbBaseURL = up.URL
	srv.cfg.TmdbImageBase = up.URL + "/img"

	code, resp := postJSON(t, srv, "/api/item/scrape", map[string]any{"id": pub})
	if code != 200 || resp["ok"] != true {
		t.Fatalf("scrape status=%d resp=%v", code, resp)
	}
	var overview, genres string
	var hasPoster, year int
	if err := srv.cat.db.QueryRow("select overview,genres,has_poster,year from item where public_id=?", pub).Scan(&overview, &genres, &hasPoster, &year); err != nil {
		t.Fatal(err)
	}
	if overview != "TMDB简介" || hasPoster != 1 || year != 2025 || !strings.Contains(genres, "剧情") {
		t.Fatalf("applied fields: overview=%q genres=%q has_poster=%d year=%d", overview, genres, hasPoster, year)
	}
	poster := filepath.Join(srv.scrapeDataDir(), "artwork", pub+"-poster.jpg")
	if st, err := os.Stat(poster); err != nil || st.Size() != int64(len(img)) {
		t.Fatalf("poster not saved: %v", err)
	}
	// Rescan wipes item fields from folder metadata; the override must reapply.
	if !srv.cat.rescanItem(pub) {
		t.Fatal("rescanItem failed")
	}
	if err := srv.cat.db.QueryRow("select overview,has_poster from item where public_id=?", pub).Scan(&overview, &hasPoster); err != nil {
		t.Fatal(err)
	}
	if overview != "TMDB简介" || hasPoster != 1 {
		t.Fatalf("override not reapplied after rescan: overview=%q has_poster=%d", overview, hasPoster)
	}

	// An MDC library must be rejected.
	if _, err := srv.cat.db.Exec("update library set name='A', root_path='/av1/R+18/JAV/A', host_root='/av1/R+18/JAV/A' where id=(select id from library limit 1)"); err != nil {
		t.Fatal(err)
	}
	var pubMdc string
	if err := srv.cat.db.QueryRow("select public_id from item where rel_dir='其他影片' limit 1").Scan(&pubMdc); err != nil {
		t.Fatal(err)
	}
	code, resp = postJSON(t, srv, "/api/item/scrape", map[string]any{"id": pubMdc})
	if code != 400 || !strings.Contains(orEmpty(resp["error"]), "正经库") {
		t.Fatalf("expected MDC rejection, got %d %v", code, resp)
	}
}

func TestGapBatchTMDBSkipsMDC(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/search/movie"):
			_, _ = w.Write([]byte(`{"results":[{"id":42,"title":"其他影片","release_date":"2025-02-03","overview":"TMDB简介","vote_count":200}]}`))
		case r.URL.Path == "/movie/42":
			_, _ = w.Write([]byte(`{"id":42,"title":"其他影片","overview":"TMDB简介","release_date":"2025-02-03","poster_path":"/p.jpg"}`))
		case strings.HasPrefix(r.URL.Path, "/img/"):
			_, _ = w.Write([]byte("xxxx"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	srv.cfg.TmdbAPIKey = "test-key"
	srv.cfg.TmdbBaseURL = up.URL
	srv.cfg.TmdbImageBase = up.URL + "/img"

	code, job := postJSON(t, srv, "/api/gaps/batch/tmdb", map[string]any{"lib": "测试库", "filter": "overview", "limit": 10})
	if code != 200 || job["kind"] != "tmdb" {
		t.Fatalf("batch start status=%d resp=%v", code, job)
	}
	id := orEmpty(job["id"])
	var done map[string]any
	for i := 0; i < 200; i++ {
		_, st := getJSON(t, srv, "/api/gaps/batch/status?id="+id)
		if st["status"] != "running" {
			done = st
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if done == nil || done["status"] != "done" {
		t.Fatalf("batch did not finish: %v", done)
	}
	if f, _ := done["filled"].(float64); f < 1 {
		t.Fatalf("expected at least 1 filled, got %v", done)
	}
	var overview string
	if err := srv.cat.db.QueryRow("select overview from item where rel_dir='其他影片' limit 1").Scan(&overview); err != nil {
		t.Fatal(err)
	}
	if overview != "TMDB简介" {
		t.Fatalf("overview not filled: %q", overview)
	}
}

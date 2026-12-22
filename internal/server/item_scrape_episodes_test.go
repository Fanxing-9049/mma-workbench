package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestEpisodeScrapeFillsMissingOnly(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/search/tv"):
			_, _ = w.Write([]byte(`{"results":[{"id":99,"name":"测试剧集A","first_air_date":"2024-05-01","overview":"剧集简介","vote_count":300}]}`))
		case r.URL.Path == "/tv/99/season/1":
			_, _ = w.Write([]byte(`{"season_number":1,"episodes":[{"episode_number":1,"name":"第一话","overview":"第一集简介","still_path":"/s1.jpg"},{"episode_number":2,"name":"第二话","overview":"","still_path":"/s2.jpg"}]}`))
		case strings.HasPrefix(r.URL.Path, "/img/"):
			_, _ = w.Write([]byte(strings.Repeat("x", 5000)))
		default:
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	srv.cfg.TmdbAPIKey = "test-key"
	srv.cfg.TmdbBaseURL = up.URL
	srv.cfg.TmdbImageBase = up.URL + "/img"

	var pub string
	if err := srv.cat.db.QueryRow("select public_id from item where rel_dir='测试剧集A' limit 1").Scan(&pub); err != nil {
		t.Fatal(err)
	}
	// Local NFO on episode 1 must win over TMDB.
	writeTestFile(t, filepath.Join(libRoot, "测试剧集A", "S01E01.nfo"), `<episodedetails>
  <title>本地标题</title>
  <plot>本地简介</plot>
</episodedetails>`)
	if !srv.cat.rescanItem(pub) {
		t.Fatal("rescanItem failed")
	}
	code, resp := postJSON(t, srv, "/api/item/scrape/episodes", map[string]any{"id": pub})
	if code != 200 || resp["ok"] != true {
		t.Fatalf("episode scrape status=%d resp=%v", code, resp)
	}
	var t1, p1, t2, p2 string
	if err := srv.cat.db.QueryRow(`select coalesce(ep_title,''),coalesce(ep_plot,'') from media_file where item_id=(select id from item where public_id=?) and episode_no=1`, pub).Scan(&t1, &p1); err != nil {
		t.Fatal(err)
	}
	if err := srv.cat.db.QueryRow(`select coalesce(ep_title,''),coalesce(ep_plot,'') from media_file where item_id=(select id from item where public_id=?) and episode_no=2`, pub).Scan(&t2, &p2); err != nil {
		t.Fatal(err)
	}
	if t1 != "本地标题" || p1 != "本地简介" {
		t.Fatalf("local NFO should win: ep1 title=%q plot=%q", t1, p1)
	}
	if t2 != "第二话" || p2 != "" {
		t.Fatalf("ep2 should fill title only: title=%q plot=%q", t2, p2)
	}
	var still string
	if err := srv.cat.db.QueryRow(`select coalesce(ep_still,'') from media_file where item_id=(select id from item where public_id=?) and episode_no=2`, pub).Scan(&still); err != nil {
		t.Fatal(err)
	}
	if still == "" {
		t.Fatal("ep2 still not recorded")
	}
	if st, err := os.Stat(filepath.Join(srv.scrapeDataDir(), "artwork", still)); err != nil || st.Size() == 0 {
		t.Fatalf("still file missing: %q err=%v", still, err)
	}
	var fid int64
	if err := srv.cat.db.QueryRow(`select id from media_file where item_id=(select id from item where public_id=?) and episode_no=2`, pub).Scan(&fid); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/emby/epthumb?id="+pub+"&fid="+strconv.FormatInt(fid, 10), nil)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	if rr.Code != 200 || len(rr.Body.Bytes()) != 5000 {
		t.Fatalf("epthumb fallback status=%d body=%q", rr.Code, rr.Body.String())
	}
	// Rescan clears indexed fields from files; override must restore them.
	if !srv.cat.rescanItem(pub) {
		t.Fatal("second rescan failed")
	}
	if err := srv.cat.db.QueryRow(`select coalesce(ep_title,''),coalesce(ep_plot,'') from media_file where item_id=(select id from item where public_id=?) and episode_no=2`, pub).Scan(&t2, &p2); err != nil {
		t.Fatal(err)
	}
	if t2 != "第二话" {
		t.Fatalf("override not reapplied after rescan: ep2 title=%q", t2)
	}
	// Second scrape should not overwrite existing values.
	code, resp = postJSON(t, srv, "/api/item/scrape/episodes", map[string]any{"id": pub})
	if code != 200 {
		t.Fatalf("second scrape status=%d resp=%v", code, resp)
	}
	if filled, _ := resp["filled"].(float64); filled != 0 {
		t.Fatalf("second scrape should fill 0, got %v", resp["filled"])
	}
}

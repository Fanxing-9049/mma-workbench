package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mma/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func setupCatalogTestServer(t *testing.T, watch bool) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	libRoot := filepath.Join(dir, "lib")
	show := filepath.Join(libRoot, "测试剧集A")
	writeTestFile(t, filepath.Join(show, "S01E01.mp4"), "video-one")
	writeTestFile(t, filepath.Join(show, "S01E02.mkv"), "video-two")
	writeTestFile(t, filepath.Join(show, "tvshow.nfo"), `<tvshow>
  <title>测试剧集A</title>
  <plot>这是测试简介</plot>
  <year>2024</year>
  <num>TEST-001</num>
  <premiered>2024-05-01</premiered>
  <genre>剧情</genre>
  <tag>测试</tag>
</tvshow>`)
	writeTestFile(t, filepath.Join(show, "poster.jpg"), "fake-poster")
	writeTestFile(t, filepath.Join(show, "S01E01.zh.srt"), "1\n00:00:01,000 --> 00:00:02,000\n你好\n")
	writeTestFile(t, filepath.Join(libRoot, "其他影片", "B01.strm"), "http://example.invalid/video")

	cfgPath := filepath.Join(dir, "mma.yaml")
	cfgYAML := fmt.Sprintf(`server:
  host: 127.0.0.1
  port: 19332
storage:
  data_dir: %q
  catalog_db: %q
catalog:
  enabled: true
  watch: %t
  skip_scan: false
libraries:
  - name: 测试库
    source: folder
    path: %q
`, filepath.Join(dir, "data"), filepath.Join(dir, "data", "mma_catalog.db"), watch, libRoot)
	writeTestFile(t, cfgPath, cfgYAML)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	srv := New(cfg)
	srv.StartCatalog()
	if !srv.WaitCatalogReady(10 * time.Second) {
		t.Fatal("catalog bootstrap timed out")
	}
	t.Cleanup(func() {
		srv.Close()
	})
	return srv, libRoot
}

func getJSON(t *testing.T, srv *Server, path string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s: invalid json (%d): %s", path, rr.Code, rr.Body.String())
	}
	return rr.Code, out
}

func postJSON(t *testing.T, srv *Server, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, req)
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("POST %s: invalid json (%d): %s", path, rr.Code, rr.Body.String())
	}
	return rr.Code, out
}

func TestCatalogScanQueryAndRemove(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)

	code, st := getJSON(t, srv, "/api/catalog/status")
	if code != 200 || st["enabled"] != true || st["usable"] != true {
		t.Fatalf("status = %d %#v", code, st)
	}
	if int(st["items"].(float64)) != 2 || int(st["files"].(float64)) != 3 || int(st["subtitles"].(float64)) != 1 {
		t.Fatalf("unexpected counts: %#v", st)
	}
	if st["bootstrap_done"] != true {
		t.Fatalf("bootstrap_done = %v", st["bootstrap_done"])
	}

	code, page := getJSON(t, srv, "/api/catalog/items?lib="+store.PyQuote("测试库", "")+"&q="+store.PyQuote("测试剧", ""))
	if code != 200 || int(page["total"].(float64)) != 1 {
		t.Fatalf("items = %d %#v", code, page)
	}
	items := page["items"].([]any)
	it := items[0].(map[string]any)
	if it["name"] != "测试剧集A" || it["num"] != "TEST-001" || it["year"].(float64) != 2024 {
		t.Fatalf("item = %#v", it)
	}
	if it["has_poster"] != true || it["has_overview"] != true {
		t.Fatalf("item flags = %#v", it)
	}
	if int(it["media_count"].(float64)) != 2 || int(it["episode_count"].(float64)) != 2 || it["is_series"] != true {
		t.Fatalf("item episode fields = %#v", it)
	}
	if it["premiere"] != "2024-05-01" {
		t.Fatalf("premiere = %v", it["premiere"])
	}

	// Removing a folder directly and rescanning must soft-delete its item.
	if err := os.RemoveAll(filepath.Join(libRoot, "其他影片")); err != nil {
		t.Fatal(err)
	}
	lib, ok := srv.catalogLibraryByName("测试库")
	if !ok {
		t.Fatal("library not found")
	}
	srv.cat.scanFolder(lib, filepath.Join(libRoot, "其他影片"), true)
	code, st = getJSON(t, srv, "/api/catalog/status")
	if code != 200 || int(st["items"].(float64)) != 1 {
		t.Fatalf("after remove status = %d %#v", code, st)
	}
	code, page = getJSON(t, srv, "/api/catalog/items?lib="+store.PyQuote("测试库", ""))
	if code != 200 || int(page["total"].(float64)) != 1 {
		t.Fatalf("after remove items = %d %#v", code, page)
	}
}

func TestCatalogWatcherAndToggle(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)

	code, ws := getJSON(t, srv, "/api/catalog/watch/status")
	if code != 200 || ws["enabled"] != false {
		t.Fatalf("watch status before = %d %#v", code, ws)
	}
	code, out := postJSON(t, srv, "/api/catalog/watch", map[string]any{"enabled": true})
	if code != 200 || out["enabled"] != true {
		t.Fatalf("watch enable = %d %#v", code, out)
	}
	b, err := os.ReadFile(srv.cfg.ConfigFile)
	if err != nil || !strings.Contains(string(b), "watch: true") {
		t.Fatalf("config not persisted: %v %s", err, string(b))
	}

	// Wait for the watcher to start, then create a new folder with a video.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, ws = getJSON(t, srv, "/api/catalog/watch/status")
		if ws["enabled"] == true && int(ws["watches"].(float64)) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ws["enabled"] != true || int(ws["watches"].(float64)) == 0 {
		t.Fatalf("watcher not running: %#v", ws)
	}
	newDir := filepath.Join(libRoot, "新剧集C")
	writeTestFile(t, filepath.Join(newDir, "C01.mp4"), "new-video")
	writeTestFile(t, filepath.Join(newDir, "tvshow.nfo"), "<tvshow><title>新剧集C</title></tvshow>")

	deadline = time.Now().Add(8 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		_, page := getJSON(t, srv, "/api/catalog/items?lib="+store.PyQuote("测试库", ""))
		if int(page["total"].(float64)) >= 3 {
			found = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !found {
		_, st := getJSON(t, srv, "/api/catalog/status")
		_, ws = getJSON(t, srv, "/api/catalog/watch/status")
		_, page := getJSON(t, srv, "/api/catalog/items?lib="+store.PyQuote("测试库", ""))
		t.Fatalf("watcher did not index new folder: status=%#v watch=%#v page=%#v", st, ws, page)
	}
	_, ws = getJSON(t, srv, "/api/catalog/watch/status")
	if int(ws["events"].(float64)) == 0 {
		t.Fatalf("watch events = %#v", ws)
	}

	// Removing the watched directory must soft-delete its item.
	if err := os.RemoveAll(newDir); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(8 * time.Second)
	removed := false
	for time.Now().Before(deadline) {
		_, page := getJSON(t, srv, "/api/catalog/items?lib="+store.PyQuote("测试库", ""))
		if int(page["total"].(float64)) == 2 {
			removed = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !removed {
		_, st := getJSON(t, srv, "/api/catalog/status")
		t.Fatalf("watcher did not remove deleted folder: %#v", st)
	}

	code, out = postJSON(t, srv, "/api/catalog/watch", map[string]any{"enabled": false})
	if code != 200 || out["enabled"] != false {
		t.Fatalf("watch disable = %d %#v", code, out)
	}
}

func TestEventHubBroadcast(t *testing.T) {
	h := newEventHub()
	ch := h.Subscribe()
	h.Broadcast("item", map[string]any{"action": "added", "id": "abc"})
	select {
	case msg := <-ch:
		if !strings.Contains(msg, "event: item") || !strings.Contains(msg, `"id":"abc"`) {
			t.Fatalf("unexpected message: %q", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("no event received")
	}
	h.Unsubscribe(ch)
}

func TestAddLibraryWithWatcherScansOnlyNewLibrary(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, true)
	// Wait for the watcher to finish registering watches.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, ws := getJSON(t, srv, "/api/catalog/watch/status")
		if ws["enabled"] == true && int(numInt(ws["watches"])) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	newRoot := filepath.Join(filepath.Dir(libRoot), "newlib")
	writeTestFile(t, filepath.Join(newRoot, "新剧", "S01E01.mp4"), "new-video")
	start := time.Now()
	code, out := postJSON(t, srv, "/api/libs", map[string]any{"libraries": []any{
		map[string]any{"name": "测试库", "source": "folder", "path": libRoot, "home_rail": true},
		map[string]any{"name": "新库", "source": "local", "path": newRoot, "home_rail": true},
	}})
	if code != 200 {
		t.Fatalf("add library = %d %#v", code, out)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("adding library blocked for %s", d)
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, items := getJSON(t, srv, "/api/emby/items?lib="+store.PyQuote("新库", "")+"&filter=all&q=&page=1&size=10")
		if numInt(items["total"]) == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, items := getJSON(t, srv, "/api/emby/items?lib="+store.PyQuote("新库", "")+"&filter=all&q=&page=1&size=10")
	t.Fatalf("new library was not scanned: %#v", items)
}

func TestCatalogWatchTargetsCoalesce(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	c := srv.ensureCatalog()
	show := filepath.Join(libRoot, "测试剧集A")
	// A burst of file events in one folder collapses to a single rescan.
	targets := c.watchTargets([]string{
		filepath.Join(show, "S01E01.mp4"),
		filepath.Join(show, "S01E02.mkv"),
		filepath.Join(show, "poster.jpg"),
		filepath.Join(show, "S01E01.zh.srt"),
		filepath.Join(show, "tvshow.nfo"),
		filepath.Join(show, "S01E03.mp4"),
	})
	if len(targets) != 1 || targets[0] != show {
		t.Fatalf("watchTargets = %#v, want [%s]", targets, show)
	}
	// A descendant target is pruned when its ancestor directory is also due.
	sub := filepath.Join(show, "Season 1")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	targets = c.watchTargets([]string{show, filepath.Join(sub, "S01E04.mp4")})
	if len(targets) != 1 || targets[0] != show {
		t.Fatalf("watchTargets ancestor prune = %#v", targets)
	}
	// Irrelevant files and paths outside libraries are ignored.
	writeTestFile(t, filepath.Join(show, "notes.txt"), "notes")
	if got := c.watchTargets([]string{filepath.Join(show, "notes.txt")}); len(got) != 0 {
		t.Fatalf("non-media file produced targets: %#v", got)
	}
	if got := c.watchTargets([]string{filepath.Join(t.TempDir(), "x.mp4")}); len(got) != 0 {
		t.Fatalf("outside path produced targets: %#v", got)
	}
	// Processing a batch indexes the folder once and keeps all files.
	writeTestFile(t, filepath.Join(show, "S01E05.mkv"), "video-five")
	c.processWatchPaths(nil, []string{filepath.Join(show, "S01E05.mkv"), filepath.Join(show, "S01E05.mkv")})
	var n int
	if err := c.db.QueryRow("select count(*) from media_file where host_path like '%S01E05.mkv'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("S01E05 rows = %d (err %v)", n, err)
	}
}

func TestBackfillStrmURLsBatched(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	c := srv.ensureCatalog()
	dir := filepath.Join(libRoot, "批量剧")
	for i := 0; i < 600; i++ {
		writeTestFile(t, filepath.Join(dir, fmt.Sprintf("S01E%03d.strm", i+1)), fmt.Sprintf("http://example.invalid/v/%d\n", i))
	}
	lib := srv.getLibraries()[0]
	c.scanFolder(lib, dir, true)
	if _, err := c.db.Exec("update media_file set strm_url='' where kind='strm'"); err != nil {
		t.Fatal(err)
	}
	srv.backfillStrmURLs()
	var missing int
	if err := c.db.QueryRow("select count(*) from media_file where kind='strm' and coalesce(strm_url,'')=''").Scan(&missing); err != nil {
		t.Fatal(err)
	}
	if missing != 0 {
		t.Fatalf("strm_url still empty for %d rows", missing)
	}
	var u string
	if err := c.db.QueryRow("select strm_url from media_file where host_path like '%S01E001.strm'").Scan(&u); err != nil || u != "http://example.invalid/v/0" {
		t.Fatalf("backfilled url = %q (err %v)", u, err)
	}
	// strmURLIndex reads from SQL after the backfill.
	if libName := srv.libraryOfStrmURL("http://example.invalid/v/599"); libName != "测试库" {
		t.Fatalf("libraryOfStrmURL = %q", libName)
	}
}

func TestCatalogLargeLibraryScanBaseline(t *testing.T) {
	if testing.Short() {
		t.Skip("skip large scan baseline in -short")
	}
	srv, libRoot := setupCatalogTestServer(t, false)
	c := srv.ensureCatalog()
	const shows = 300
	const eps = 4
	root := filepath.Join(libRoot, "大库基准")
	for i := 0; i < shows; i++ {
		showDir := filepath.Join(root, fmt.Sprintf("剧集%04d", i))
		writeTestFile(t, filepath.Join(showDir, "tvshow.nfo"), fmt.Sprintf("<tvshow><title>剧集%04d</title><year>2024</year></tvshow>", i))
		for e := 1; e <= eps; e++ {
			writeTestFile(t, filepath.Join(showDir, fmt.Sprintf("S01E%02d.mp4", e)), "x")
		}
	}
	lib := srv.getLibraries()[0]
	start := time.Now()
	c.scanLibrary(lib, true)
	dur := time.Since(start)
	var items, files int
	_ = c.db.QueryRow("select count(*) from item i join library l on l.id=i.library_id where l.name=? and i.deleted_at=0", lib.Name).Scan(&items)
	_ = c.db.QueryRow("select count(*) from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id where l.name=?", lib.Name).Scan(&files)
	if items < shows || files < shows*eps {
		t.Fatalf("scan indexed items=%d files=%d, want >= %d/%d", items, files, shows, shows*eps)
	}
	t.Logf("scan baseline: %d shows / %d episodes -> items=%d files=%d in %s", shows, shows*eps, items, files, dur.Round(time.Millisecond))
	if dur > 90*time.Second {
		t.Fatalf("large scan too slow: %s", dur)
	}
}

func TestEmbyActionSingleEpisodeFileID(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	c := srv.ensureCatalog()
	var itemID int64
	var pub string
	if err := c.db.QueryRow(`select id, public_id from item where title='测试剧集A'`).Scan(&itemID, &pub); err != nil {
		t.Fatal(err)
	}
	var f1, f2 int64
	if err := c.db.QueryRow(`select id from media_file where item_id=? and host_path like '%S01E01.mp4'`, itemID).Scan(&f1); err != nil {
		t.Fatal(err)
	}
	if err := c.db.QueryRow(`select id from media_file where item_id=? and host_path like '%S01E02.mkv'`, itemID).Scan(&f2); err != nil {
		t.Fatal(err)
	}
	const u = "u_ep"
	playedOf := func(fid int64) int {
		var p int
		_ = srv.userDB().QueryRow(`select coalesce(played,0) from media_user where item_id=? and media_file_id=? and user_key=?`, itemID, fid, u).Scan(&p)
		return p
	}
	itemPlayed := func() int {
		var p int
		_ = srv.userDB().QueryRow(`select coalesce(played,0) from item_user where item_id=? and user_key=?`, itemID, u).Scan(&p)
		return p
	}
	// Mark only episode 1 played: episode 2 and the series item stay unplayed.
	if !srv.catalogAction(pub, "played", f1, u) {
		t.Fatal("catalogAction played f1 returned false")
	}
	if playedOf(f1) != 1 || playedOf(f2) != 0 || itemPlayed() != 0 {
		t.Fatalf("after f1: played f1=%d f2=%d item=%d", playedOf(f1), playedOf(f2), itemPlayed())
	}
	// Mark episode 2 too: series item becomes played.
	if !srv.catalogAction(pub, "played", f2, u) {
		t.Fatal("catalogAction played f2 returned false")
	}
	if playedOf(f1) != 1 || playedOf(f2) != 1 || itemPlayed() != 1 {
		t.Fatalf("after f2: played f1=%d f2=%d item=%d", playedOf(f1), playedOf(f2), itemPlayed())
	}
	// Unplay episode 1: series item drops back to unplayed, episode 2 stays played.
	if !srv.catalogAction(pub, "unplayed", f1, u) {
		t.Fatal("catalogAction unplayed f1 returned false")
	}
	if playedOf(f1) != 0 || playedOf(f2) != 1 || itemPlayed() != 0 {
		t.Fatalf("after unplayed f1: played f1=%d f2=%d item=%d", playedOf(f1), playedOf(f2), itemPlayed())
	}
	// Unknown file id must not mark the series item.
	if srv.catalogAction(pub, "played", 999999, u) {
		t.Fatal("unknown file_id should return false")
	}
	if itemPlayed() != 0 {
		t.Fatalf("item played after bad file_id = %d", itemPlayed())
	}
}

func TestMdcUnlinkedItemState(t *testing.T) {
	out := map[string]any{"mdc_state": "linked", "mdc_id": 123, "mdc_number": "ABC-001", "mdc_status": 2}
	applyMdcState(out, true, mdcItemInfo{}, false)
	if out["mdc_state"] != "unlinked" || out["mdc_id"] != nil || out["mdc_number"] != "" || out["mdc_status"] != nil {
		t.Fatalf("unlinked state = %#v", out)
	}
	if out["mdc_lib"] != true {
		t.Fatalf("mdc_lib = %v, want true", out["mdc_lib"])
	}
	// Non-MDC libraries are marked non_mdc and carry no linkage.
	out2 := map[string]any{}
	applyMdcState(out2, false, mdcItemInfo{}, false)
	if out2["mdc_state"] != "non_mdc" || out2["mdc_lib"] != false || out2["mdc_id"] != nil {
		t.Fatalf("non_mdc state = %#v", out2)
	}
	// Linked item exposes the MDC task fields.
	out3 := map[string]any{}
	applyMdcState(out3, true, mdcItemInfo{ID: 42, Number: "ABC-002", Status: 1, Stage: 3}, true)
	if out3["mdc_state"] != "linked" || out3["mdc_id"] != int64(42) || out3["mdc_number"] != "ABC-002" || out3["mdc_stage"] != 3 {
		t.Fatalf("linked state = %#v", out3)
	}
}

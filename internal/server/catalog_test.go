package server

import (
	"bytes"
	"encoding/json"
	"fmt"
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

	code, page := getJSON(t, srv, "/api/catalog/items?lib="+pyQuote("测试库", "")+"&q="+pyQuote("测试剧", ""))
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
	code, page = getJSON(t, srv, "/api/catalog/items?lib="+pyQuote("测试库", ""))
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
		_, page := getJSON(t, srv, "/api/catalog/items?lib="+pyQuote("测试库", ""))
		if int(page["total"].(float64)) >= 3 {
			found = true
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !found {
		_, st := getJSON(t, srv, "/api/catalog/status")
		_, ws = getJSON(t, srv, "/api/catalog/watch/status")
		_, page := getJSON(t, srv, "/api/catalog/items?lib="+pyQuote("测试库", ""))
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
		_, page := getJSON(t, srv, "/api/catalog/items?lib="+pyQuote("测试库", ""))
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
	ch := h.subscribe()
	h.broadcast("item", map[string]any{"action": "added", "id": "abc"})
	select {
	case msg := <-ch:
		if !strings.Contains(msg, "event: item") || !strings.Contains(msg, `"id":"abc"`) {
			t.Fatalf("unexpected message: %q", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("no event received")
	}
	h.unsubscribe(ch)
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
		_, items := getJSON(t, srv, "/api/emby/items?lib="+pyQuote("新库", "")+"&filter=all&q=&page=1&size=10")
		if numInt(items["total"]) == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_, items := getJSON(t, srv, "/api/emby/items?lib="+pyQuote("新库", "")+"&filter=all&q=&page=1&size=10")
	t.Fatalf("new library was not scanned: %#v", items)
}

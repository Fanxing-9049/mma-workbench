package server

import (
	"encoding/json"
	"mma/internal/store"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func TestFolderLibraryEndpoints(t *testing.T) {
	e := newTestEnv(t, true)
	libRoot := filepath.Join(e.mediaDir, "library")

	code, items := e.getJSON("/api/lib/items?lib=FolderLib&page=1&size=60")
	if code != 200 || numInt(items["total"]) != 3 {
		t.Fatalf("lib items: %d %v", code, items)
	}
	byRel := map[string]map[string]any{}
	for _, x := range items["items"].([]any) {
		m := x.(map[string]any)
		byRel[m["rel"].(string)] = m
	}
	fa, ok := byRel["FolderA"]
	if !ok || fa["name"] != "Folder A Title" || fa["lib"] != "FolderLib" || fa["has_poster"] != true || fa["has_overview"] != true {
		t.Fatalf("FolderA item: %v", fa)
	}
	if !strings.HasPrefix(fa["poster"].(string), "/api/lib/poster?lib=FolderLib&d=FolderA") {
		t.Fatalf("FolderA poster: %v", fa["poster"])
	}
	fb := byRel["FolderB"]
	if fb["name"] != "FolderB" || fb["has_nfo"] != nil && fb["has_nfo"] != false {
		t.Fatalf("FolderB item: %v", fb)
	}
	fc := byRel["FolderC"]
	if fc["name"] != "Zed" || fc["has_poster"] != false || fc["poster"] != "" || fc["has_overview"] != false {
		t.Fatalf("FolderC item: %v", fc)
	}
	// pagination
	_, p2 := e.getJSON("/api/lib/items?lib=FolderLib&page=2&size=1")
	if len(p2["items"].([]any)) != 1 || numInt(p2["size"]) != 1 {
		t.Fatalf("lib page2: %v", p2)
	}
	_, p99 := e.getJSON("/api/lib/items?lib=FolderLib&page=99&size=60")
	if len(p99["items"].([]any)) != 0 {
		t.Fatalf("lib page99: %v", p99)
	}
	if code, r := e.getJSON("/api/lib/items?lib=小姐姐A"); code != 400 || r["error"] != "not a folder lib" {
		t.Fatalf("lib items non-folder: %d %v", code, r)
	}

	// detail
	code, d := e.getJSON("/api/lib/detail?lib=FolderLib&rel=FolderA")
	if code != 200 || d["name"] != "Folder A Title" || d["plot"] != "Folder plot" || d["year"] != "2020" || d["has_nfo"] != true {
		t.Fatalf("detail FolderA: %d %v", code, d)
	}
	if d["kind"] != "folder" || d["lib"] != "FolderLib" || d["rel"] != "FolderA" {
		t.Fatalf("detail keys: %v", d)
	}
	vs := d["versions"].([]any)
	if len(vs) != 3 {
		t.Fatalf("versions: %v", vs)
	}
	labels := map[string]bool{}
	curLabel := ""
	for _, v := range vs {
		vm := v.(map[string]any)
		labels[vm["label"].(string)] = true
		if vm["current"] == true {
			curLabel = vm["label"].(string)
		}
	}
	if !labels["1080p"] || !labels["4K"] || !labels["默认"] || curLabel != "1080p" {
		t.Fatalf("version labels=%v cur=%s", labels, curLabel)
	}
	if !strings.HasPrefix(d["poster"].(string), "/api/lib/file?p=") || !strings.HasPrefix(d["backdrop"].(string), "/api/lib/file?p=") {
		t.Fatalf("detail urls: %v %v", d["poster"], d["backdrop"])
	}
	_, db := e.getJSON("/api/lib/detail?lib=FolderLib&rel=FolderB")
	if db["has_nfo"] != false || db["name"] != "FolderB" {
		t.Fatalf("detail FolderB: %v", db)
	}
	vbs := db["versions"].([]any)
	if len(vbs) != 1 || vbs[0].(map[string]any)["kind"] != "local" {
		t.Fatalf("FolderB versions: %v", vbs)
	}
	if code, _ := e.getJSON("/api/lib/detail?lib=FolderLib&rel=Nope"); code != 404 {
		t.Fatalf("detail missing: %d", code)
	}

	// play local
	code, pl := e.getJSON("/api/lib/play?lib=FolderLib&rel=FolderB")
	if code != 200 || pl["ok"] != true || pl["kind"] != "folder" || pl["offline"] != true || pl["file"] != "y.mkv" || pl["container"] != "mkv" {
		t.Fatalf("play FolderB: %d %v", code, pl)
	}
	wantSrc := "/api/local/stream?p=" + store.PyQuote(filepath.Join(libRoot, "FolderB", "y.mkv"), "")
	if pl["src"] != wantSrc {
		t.Fatalf("play src: %v want %v", pl["src"], wantSrc)
	}
	playlist := pl["playlist"].([]any)
	if len(playlist) != 3 || numInt(pl["index"]) < 0 || numInt(pl["index"]) > 2 {
		t.Fatalf("playlist: %v idx=%v", playlist, pl["index"])
	}
	curPl := playlist[numInt(pl["index"])].(map[string]any)
	if curPl["rel"] != "FolderB" || curPl["lib"] != "FolderLib" {
		t.Fatalf("playlist current: %v", curPl)
	}
	if pl["versions"].([]any)[0].(map[string]any)["label"] != "默认" {
		t.Fatalf("play versions: %v", pl["versions"])
	}
	// version switch to strm
	_, pl2 := e.getJSON("/api/lib/play?lib=FolderLib&rel=FolderB&ver=y.strm")
	if pl2["file"] != "y.strm" || !strings.HasPrefix(pl2["src"].(string), "/api/lib/stream?") {
		t.Fatalf("play strm: %v", pl2)
	}
	if !strings.HasPrefix(pl2["proxy_src"].(string), "/api/emby/media?u=") {
		t.Fatalf("play strm proxy_src: %v", pl2)
	}
	// play strm-only folder
	code, plc := e.getJSON("/api/lib/play?lib=FolderLib&rel=FolderC")
	if code != 200 || plc["file"] != "z.strm" || plc["container"] != "strm" {
		t.Fatalf("play FolderC: %d %v", code, plc)
	}
	wantSrcC := "/api/lib/stream?lib=FolderLib&rel=FolderC"
	if plc["src"] != wantSrcC {
		t.Fatalf("playC src: %v want %v", plc["src"], wantSrcC)
	}
	wantProxyC := "/api/emby/media?u=" + store.PyQuote(e.up.srv.URL+"/api/strm302/play?pickcode=abc123", "")
	if plc["proxy_src"] != wantProxyC {
		t.Fatalf("playC proxy_src: %v want %v", plc["proxy_src"], wantProxyC)
	}
	if plc["versions"].([]any)[0].(map[string]any)["kind"] != "strm" {
		t.Fatalf("playC versions: %v", plc["versions"])
	}
	if code, _ := e.getJSON("/api/lib/play?lib=FolderLib&rel=Nope"); code != 404 {
		t.Fatalf("play missing: %d", code)
	}
	if code, _ := e.getJSON("/api/lib/play?lib=小姐姐A&rel=FolderA"); code != 404 {
		t.Fatalf("play emby lib: %d", code)
	}

	// /api/lib/file
	posterA := filepath.Join(libRoot, "FolderA", "poster.jpg")
	code, b := e.get("/api/lib/file?lib=FolderLib&rel=FolderA&p=" + store.PyQuote(posterA, ""))
	if code != 200 || string(b) != "POSTER-FA" {
		t.Fatalf("lib file: %d %q", code, b)
	}
	if code, _ := e.get("/api/lib/file?lib=FolderLib&rel=FolderA&p=" + store.PyQuote(filepath.Join(libRoot, "FolderA", "x.mp4"), "")); code != 404 {
		t.Fatalf("lib file non-image should be 404, got %d", code)
	}
	if code, _ := e.get("/api/lib/file?lib=FolderLib&rel=FolderA&p=" + store.PyQuote(filepath.Join(e.dir, "secret.txt"), "")); code != 404 {
		t.Fatalf("lib file outside root should be 404, got %d", code)
	}

	// /api/lib/poster
	code, pb := e.get("/api/lib/poster?lib=FolderLib&d=FolderA")
	if code != 200 || string(pb) != "POSTER-FA" {
		t.Fatalf("lib poster: %d %q", code, pb)
	}
	code, pb = e.get("/api/lib/poster?lib=FolderLib&d=FolderB")
	if code != 200 || string(pb) != "POSTER-FB" {
		t.Fatalf("lib poster B: %d %q", code, pb)
	}
	if code, _ := e.get("/api/lib/poster?lib=FolderLib&d=../.."); code != 404 {
		t.Fatalf("lib poster traversal: %d", code)
	}
	if code, _ := e.get("/api/lib/poster?lib=小姐姐A&d=FolderA"); code != 404 {
		t.Fatalf("lib poster emby: %d", code)
	}

	// home lib latest uses folder scan for folder libs
	code, hl := e.getJSON("/api/home/lib_latest?lib=FolderLib&limit=18")
	if code != 200 || len(hl["items"].([]any)) != 3 || hl["lib"] != "FolderLib" {
		t.Fatalf("home lib latest folder: %d %v", code, hl)
	}
}

func TestLocalStreamRange(t *testing.T) {
	e := newTestEnv(t, true)
	libRoot := filepath.Join(e.mediaDir, "library")
	xPath := filepath.Join(libRoot, "FolderA", "x.mp4")
	q := "/api/local/stream?p=" + store.PyQuote(xPath, "")

	code, body := e.get(q)
	if code != 200 || len(body) != 1000 || strings.Trim(string(body), "A") != "" {
		t.Fatalf("stream full: %d len=%d", code, len(body))
	}
	resp, body := e.getWithHeaders(q, map[string]string{"Range": "bytes=0-99"})
	if resp.StatusCode != 206 || len(body) != 100 || resp.Header.Get("Content-Range") != "bytes 0-99/1000" ||
		resp.Header.Get("Accept-Ranges") != "bytes" || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Fatalf("stream 0-99: %d len=%d hdr=%v", resp.StatusCode, len(body), resp.Header)
	}
	resp, body = e.getWithHeaders(q, map[string]string{"Range": "bytes=-100"})
	if resp.StatusCode != 206 || len(body) != 100 || resp.Header.Get("Content-Range") != "bytes 900-999/1000" {
		t.Fatalf("stream suffix: %d len=%d %v", resp.StatusCode, len(body), resp.Header)
	}
	resp, body = e.getWithHeaders(q, map[string]string{"Range": "bytes=900-"})
	if resp.StatusCode != 206 || len(body) != 100 || resp.Header.Get("Content-Range") != "bytes 900-999/1000" {
		t.Fatalf("stream open end: %d len=%d %v", resp.StatusCode, len(body), resp.Header)
	}
	resp, _ = e.getWithHeaders(q, map[string]string{"Range": "bytes=5000-"})
	if resp.StatusCode != 416 || resp.Header.Get("Content-Range") != "bytes */1000" {
		t.Fatalf("stream 416: %d %v", resp.StatusCode, resp.Header)
	}
	resp, body = e.getWithHeaders(q, map[string]string{"Range": "bytes=abc"})
	if resp.StatusCode != 200 || len(body) != 1000 {
		t.Fatalf("stream bad range: %d len=%d", resp.StatusCode, len(body))
	}
	resp, _ = e.getWithHeaders(q, map[string]string{"Range": "bytes=0-0,10-20"})
	if resp.StatusCode != 206 {
		t.Fatalf("stream multi-range: %d", resp.StatusCode)
	}
	// outside roots
	if code, _ := e.get("/api/local/stream?p=" + store.PyQuote(filepath.Join(e.dir, "secret.txt"), "")); code != 404 {
		t.Fatalf("stream outside root: %d", code)
	}
	if code, _ := e.get("/api/local/stream"); code != 400 {
		t.Fatalf("stream no p: %d", code)
	}
	// /av1 container path should be rejected (not a host path under a root)
	if code, _ := e.get("/api/local/stream?p=/av1/R+18/JAV/A/ABC-001/ABC-001.strm"); code != 404 {
		t.Fatalf("stream container path: %d", code)
	}
}

func TestEmbyDetailAndVersions(t *testing.T) {
	e := newTestEnv(t, true)
	code, d := e.getJSON("/api/emby/detail?id=aaaa0001")
	if code != 200 {
		t.Fatalf("detail: %d %v", code, d)
	}
	if d["name"] != "ABC-001" || d["lib"] != "小姐姐A" || d["plot"] != "Plot A" {
		t.Fatalf("detail basics: %v", d)
	}
	if numInt(d["year"]) != 2024 || d["premiere"] != time.Unix(1704067200, 0).Format("2006-01-02") {
		t.Fatalf("detail dates: year=%v premiere=%v", d["year"], d["premiere"])
	}
	if d["studio"] != "Studio A" || d["runtime"] != "120" || d["num"] != "ABC-001" {
		t.Fatalf("detail nfo fields: %v", d)
	}
	if d["has_nfo"] != true || numInt(d["width"]) != 1920 || numInt(d["height"]) != 1080 || numInt(d["size"]) != 123456 {
		t.Fatalf("detail tech: %v", d)
	}
	tags := d["tags"].([]any)
	if len(tags) != 2 || tags[0] != "Tag1" || tags[1] != "Tag2" {
		t.Fatalf("tags: %v", tags)
	}
	genres := d["genres"].([]any)
	if len(genres) != 2 || genres[0] != "Drama" || genres[1] != "Action" {
		t.Fatalf("genres: %v", genres)
	}
	actors := d["actors"].([]any)
	if len(actors) != 2 || actors[0] != "Actor A" {
		t.Fatalf("actors: %v", actors)
	}
	if d["poster"] != "/api/emby/poster?id=aaaa0001" || d["backdrop"] != "/api/emby/image?id=aaaa0001&kind=backdrop" {
		t.Fatalf("detail urls: %v %v", d["poster"], d["backdrop"])
	}
	wantFolder := filepath.Join(e.mediaDir, "R+18", "JAV", "A", "ABC-001")
	if !samePath(d["folder"].(string), wantFolder) || !samePath(d["path"].(string), filepath.Join(wantFolder, "ABC-001.strm")) {
		t.Fatalf("detail paths: %v %v", d["folder"], d["path"])
	}
	vs := d["versions"].([]any)
	// 3 versions: the .strm gets label 1080p from row height (same as Python), so it
	// dedupes with ABC-001-1080p.mp4; the cross-folder copy becomes "默认 · ABC-001".
	if len(vs) != 3 {
		t.Fatalf("versions len=%d: %v", len(vs), vs)
	}
	labels := map[string]bool{}
	for _, x := range vs {
		vm := x.(map[string]any)
		labels[vm["label"].(string)] = true
		if vm["current"] == true {
			t.Fatalf("no version should be marked current when primary file deduped: %v", vm)
		}
	}
	for _, want := range []string{"1080p", "4K", "默认 · ABC-001"} {
		if !labels[want] {
			t.Fatalf("missing version label %q in %v", want, labels)
		}
	}

	// item without overview/poster/nfo
	_, d2 := e.getJSON("/api/emby/detail?id=aaaa0002")
	if d2["name"] != "ABC-002" || d2["plot"] != "" || d2["year"] != "" || d2["backdrop"] != "" || d2["has_nfo"] != false {
		t.Fatalf("detail aaaa0002: %v", d2)
	}
	v2 := d2["versions"].([]any)
	if len(v2) != 1 || v2[0].(map[string]any)["file"] != "ABC-002.mp4" || v2[0].(map[string]any)["current"] != true {
		t.Fatalf("detail aaaa0002 versions: %v", v2)
	}
	_, d3 := e.getJSON("/api/emby/detail?id=aaaa0003")
	if d3["lib"] != "洋马" || d3["plot"] != "Plot C" {
		t.Fatalf("detail aaaa0003: %v", d3)
	}
	if code, r := e.getJSON("/api/emby/detail?id=deadbeef"); code != 404 || r["error"] != "not found" {
		t.Fatalf("detail not found: %d %v", code, r)
	}
	if code, _ := e.get("/api/emby/detail?id=xyz"); code != 400 {
		t.Fatalf("detail bad id: %d", code)
	}
}

func TestEmbyPlayAndProgress(t *testing.T) {
	e := newTestEnv(t, true)
	code, p := e.getJSON("/api/emby/play?id=aaaa0001")
	if code != 200 {
		t.Fatalf("play: %d %v", code, p)
	}
	wantSrc := "/api/emby/media?u=" + store.PyQuote(e.up.srv.URL+"/api/strm302/play?pickcode=abc123", "")
	if p["src"] != wantSrc || p["offline"] != false || p["ok"] != true {
		t.Fatalf("play src/offline: %v", p)
	}
	if p["codec"] != "h264" || p["acodec"] != "aac" || numInt(p["width"]) != 1920 || numInt(p["height"]) != 1080 {
		t.Fatalf("play streams: %v", p)
	}
	if p["container"] != "strm" || p["session"] != "sess-1" || p["msid"] != "ms-1" || p["file"] != "ABC-001.strm" {
		t.Fatalf("play meta: %v", p)
	}
	if numInt64(p["duration_ticks"]) != 72000000000 || numInt64(p["position_ticks"]) != 123456 {
		t.Fatalf("play ticks: %v", p)
	}
	if len(p["versions"].([]any)) != 3 || p["name"] != "ABC-001" || p["lib"] != "小姐姐A" {
		t.Fatalf("play versions/name: %v", p)
	}
	// Emby calls used the API key from ps.db
	if req, ok := e.up.lastReq(func(r upstreamReq) bool { return strings.HasSuffix(r.Path, "/PlaybackInfo") }); !ok || req.Token != "api-key-123" || req.Method != "POST" {
		t.Fatalf("PlaybackInfo request: %+v ok=%v", req, ok)
	}

	// local mp4 item: container derived from extension, src local stream
	_, p2 := e.getJSON("/api/emby/play?id=aaaa0002")
	if p2["container"] != "mp4" || !strings.HasPrefix(p2["src"].(string), "/api/local/stream?p=") {
		t.Fatalf("play aaaa0002: %v", p2)
	}
	// strm with badpick still resolves src
	_, p5 := e.getJSON("/api/emby/play?id=aaaa0005")
	if !strings.Contains(p5["src"].(string), "badpick") {
		t.Fatalf("play aaaa0005: %v", p5)
	}

	// progress: saved locally and reported to Emby with the user token from auth db
	code, r := e.postJSON("/api/emby/progress", map[string]any{"id": "aaaa0001", "ticks": 500, "ver": "", "msid": "ms-1", "session": "sess-1", "paused": false})
	if code != 200 || r["ok"] != true || numInt(r["code"]) != 204 {
		t.Fatalf("progress: %d %v", code, r)
	}
	req, ok := e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/Sessions/Playing/Progress" })
	if !ok || req.Token != "user-token-xyz" || !strings.Contains(req.Body, `"PositionTicks":500`) || !strings.Contains(req.Body, `"EventName":"TimeUpdate"`) {
		t.Fatalf("progress request: %+v ok=%v", req, ok)
	}
	_, p = e.getJSON("/api/emby/play?id=aaaa0001")
	if numInt64(p["position_ticks"]) != 500 {
		t.Fatalf("play after progress: %v", p["position_ticks"])
	}
	// stopped: sends Stop event with original ticks, clears local progress
	code, r = e.postJSON("/api/emby/progress", map[string]any{"id": "aaaa0001", "ticks": 777, "stopped": true})
	if code != 200 || numInt(r["code"]) != 204 {
		t.Fatalf("progress stopped: %d %v", code, r)
	}
	req, ok = e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/Sessions/Playing/Stopped" })
	if !ok || !strings.Contains(req.Body, `"PositionTicks":777`) || !strings.Contains(req.Body, `"EventName":"Stop"`) {
		t.Fatalf("stopped request: %+v ok=%v", req, ok)
	}
	_, p = e.getJSON("/api/emby/play?id=aaaa0001")
	if numInt64(p["position_ticks"]) != 123456 {
		t.Fatalf("play after stop should fall back to emby pos: %v", p["position_ticks"])
	}
	// bad id
	if code, _ := e.postJSON("/api/emby/progress", map[string]any{"id": "x", "ticks": 1}); code != 400 {
		t.Fatalf("progress bad id: %d", code)
	}
}

func TestEmbyListsAndHome(t *testing.T) {
	e := newTestEnv(t, true)
	code, pl := e.getJSON("/api/emby/playlist?id=aaaa0001")
	if code != 200 || len(pl["items"].([]any)) != 2 || numInt(pl["index"]) != 0 || pl["sid"] != "srv-1" {
		t.Fatalf("playlist: %d %v", code, pl)
	}
	_, pl3 := e.getJSON("/api/emby/playlist?id=aaaa0003")
	if len(pl3["items"].([]any)) != 1 {
		t.Fatalf("playlist single: %v", pl3)
	}

	code, its := e.getJSON("/api/emby/items?filter=all&size=10")
	if code != 200 || numInt(its["total"]) != 5 || len(its["items"].([]any)) != 5 {
		t.Fatalf("items: %d %v", code, its)
	}
	byID := map[string]map[string]any{}
	for _, x := range its["items"].([]any) {
		m := x.(map[string]any)
		byID[m["id"].(string)] = m
	}
	i1 := byID["aaaa0001"]
	if i1["lib"] != "小姐姐A" || i1["has_poster"] != true || i1["has_overview"] != true || i1["has_nfo"] != true ||
		i1["has_poster_file"] != true || i1["mdc_id"] != nil || i1["mdc_number"] != "" {
		t.Fatalf("item aaaa0001: %v", i1)
	}
	i2 := byID["aaaa0002"]
	if i2["has_poster"] != false || i2["has_overview"] != false || i2["has_nfo"] != false || i2["has_poster_file"] != true {
		t.Fatalf("item aaaa0002: %v", i2)
	}
	i5 := byID["aaaa0005"]
	if numInt(i5["mdc_id"]) != 4 || i5["mdc_number"] != "XYZ-004" || i5["has_nfo"] != false || i5["has_poster_file"] != false {
		t.Fatalf("item aaaa0005: %v", i5)
	}
	if byID["aaaa0003"]["lib"] != "洋马" {
		t.Fatalf("item aaaa0003: %v", byID["aaaa0003"])
	}
	// filters
	_, f := e.getJSON("/api/emby/items?lib=小姐姐A&filter=all&size=10")
	if numInt(f["total"]) != 2 {
		t.Fatalf("items lib A: %v", f)
	}
	_, f = e.getJSON("/api/emby/items?filter=overview&size=10")
	if numInt(f["total"]) != 1 {
		t.Fatalf("items overview filter: %v", f)
	}
	_, f = e.getJSON("/api/emby/items?filter=poster&size=10")
	if numInt(f["total"]) != 3 {
		t.Fatalf("items poster filter: %v", f)
	}
	_, f = e.getJSON("/api/emby/items?filter=any&size=10")
	if numInt(f["total"]) != 3 {
		t.Fatalf("items any filter: %v", f)
	}
	_, f = e.getJSON("/api/emby/items?filter=all&q=ABC-003&size=10")
	if numInt(f["total"]) != 1 {
		t.Fatalf("items q: %v", f)
	}
	if code, r := e.getJSON("/api/emby/items?lib=nope"); code != 400 || r["error"] != "bad lib" {
		t.Fatalf("items bad lib: %d %v", code, r)
	}
	// cached second call returns same payload
	_, again := e.getJSON("/api/emby/items?filter=all&size=10")
	if numInt(again["total"]) != 5 {
		t.Fatalf("items cache: %v", again)
	}

	// overview
	code, ov := e.getJSON("/api/emby/overview")
	if code != 200 || numInt(ov["total"]) != 5 || numInt(ov["no_poster"]) != 3 || numInt(ov["no_overview"]) != 1 || len(ov["libs"].([]any)) != 3 {
		t.Fatalf("emby overview: %d %v", code, ov)
	}
	libStats := map[string]map[string]any{}
	for _, x := range ov["libs"].([]any) {
		m := x.(map[string]any)
		libStats[m["name"].(string)] = m
	}
	if numInt(libStats["小姐姐A"]["total"]) != 2 || numInt(libStats["小姐姐A"]["no_poster"]) != 1 || numInt(libStats["小姐姐A"]["no_overview"]) != 1 {
		t.Fatalf("libStats A: %v", libStats["小姐姐A"])
	}
	if numInt(libStats["小姐姐B"]["total"]) != 2 || numInt(libStats["小姐姐B"]["no_poster"]) != 2 {
		t.Fatalf("libStats B: %v", libStats["小姐姐B"])
	}
	if numInt(libStats["洋马"]["total"]) != 1 {
		t.Fatalf("libStats 洋马: %v", libStats["洋马"])
	}

	// home latest
	code, hl := e.getJSON("/api/home/latest?limit=10")
	if code != 200 || len(hl["items"].([]any)) != 2 || hl["sid"] != "srv-1" {
		t.Fatalf("home latest: %d %v", code, hl)
	}
	first := hl["items"].([]any)[0].(map[string]any)
	if first["id"] != "aaaa0003" || first["name"] != "ABC-003" || first["lib"] != "洋马" {
		t.Fatalf("home latest first: %v", first)
	}
	second := hl["items"].([]any)[1].(map[string]any)
	if second["id"] != "aaaa0001" || second["lib"] != "小姐姐A" {
		t.Fatalf("home latest second: %v", second)
	}
	// home lib latest (emby)
	_, hlib := e.getJSON("/api/home/lib_latest?lib=小姐姐A&limit=18")
	if len(hlib["items"].([]any)) != 1 || hlib["sid"] != "srv-1" {
		t.Fatalf("home lib latest A: %v", hlib)
	}
	_, hlib3 := e.getJSON("/api/home/lib_latest?lib=洋马&limit=18")
	if len(hlib3["items"].([]any)) != 1 {
		t.Fatalf("home lib latest 洋马: %v", hlib3)
	}
	_, hlibNone := e.getJSON("/api/home/lib_latest?lib=NoSuch")
	if len(hlibNone["items"].([]any)) != 0 {
		t.Fatalf("home lib latest missing: %v", hlibNone)
	}
}

func TestEmbyPosterImageAndStream(t *testing.T) {
	e := newTestEnv(t, true)
	// local Primary wins
	code, b := e.get("/api/emby/poster?id=aaaa0001")
	if code != 200 || string(b) != "POSTER-A" {
		t.Fatalf("poster aaaa0001: %d %q", code, b)
	}
	// folder poster fallback
	code, b = e.get("/api/emby/poster?id=aaaa0002")
	if code != 200 || string(b) != "POSTER-B" {
		t.Fatalf("poster aaaa0002: %d %q", code, b)
	}
	// Emby API fallback (no local poster)
	code, b = e.get("/api/emby/poster?id=aaaa0004")
	if code != 200 || string(b) != "EMBY-PRIMARY-THUMB" {
		t.Fatalf("poster aaaa0004: %d %q", code, b)
	}
	req, ok := e.up.lastReq(func(r upstreamReq) bool { return strings.HasSuffix(r.Path, "/Images/Primary") })
	if !ok || !strings.Contains(req.RawQuery, "maxHeight=420") {
		t.Fatalf("poster fallback request: %+v ok=%v", req, ok)
	}
	// backdrop local
	code, b = e.get("/api/emby/image?id=aaaa0001&kind=backdrop")
	if code != 200 || string(b) != "FANART-A" {
		t.Fatalf("image backdrop local: %d %q", code, b)
	}
	// backdrop fallback to Emby
	code, b = e.get("/api/emby/image?id=aaaa0003&kind=backdrop")
	if code != 200 || string(b) != "EMBY-BACKDROP" {
		t.Fatalf("image backdrop fallback: %d %q", code, b)
	}
	// poster kind fallback for aaaa0004 (no local art)
	code, b = e.get("/api/emby/image?id=aaaa0004&kind=poster")
	if code != 200 || string(b) != "EMBY-PRIMARY" {
		t.Fatalf("image poster fallback: %d %q", code, b)
	}
	if code, _ := e.get("/api/emby/poster?id=abc"); code != 400 {
		t.Fatalf("poster bad id: %d", code)
	}

	// /api/emby/stream -> 302 to Emby with api key, using request host + Emby port
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	req2, _ := http.NewRequest("GET", e.httpSrv.URL+"/api/emby/stream?id=aaaa0001&msid=ms-1", nil)
	resp, err := client.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	pu, _ := url.Parse(e.cfg.EmbyURL)
	wantLoc := "http://" + strings.Split(req2.URL.Host, ":")[0] + ":" + pu.Port() + "/Videos/aaaa0001/stream?Static=true&MediaSourceId=ms-1&api_key=api-key-123"
	if resp.StatusCode != 302 || resp.Header.Get("Location") != wantLoc {
		t.Fatalf("emby stream: %d loc=%q want=%q", resp.StatusCode, resp.Header.Get("Location"), wantLoc)
	}
	if code, _ := e.get("/api/emby/stream?id=bad"); code != 400 {
		t.Fatalf("emby stream bad id: %d", code)
	}
}

func TestEmbyActions(t *testing.T) {
	e := newTestEnv(t, true)
	// refresh
	code, r := e.postJSON("/api/emby/action", map[string]any{"id": "aaaa0001", "action": "refresh"})
	if code != 200 || r["ok"] != true || numInt(r["code"]) != 204 {
		t.Fatalf("refresh: %d %v", code, r)
	}
	req, ok := e.up.lastReq(func(r upstreamReq) bool { return strings.HasSuffix(r.Path, "/Refresh") })
	if !ok || req.Method != "POST" || !strings.Contains(req.RawQuery, "MetadataRefreshMode=FullRefresh") ||
		!strings.Contains(req.RawQuery, "ReplaceAllMetadata=false") || req.Token != "api-key-123" {
		t.Fatalf("refresh request: %+v ok=%v", req, ok)
	}

	// nfo_push: reads NFO, fetches DTO, POSTs modified DTO
	e.up.takeReqs()
	code, r = e.postJSON("/api/emby/action", map[string]any{"id": "aaaa0001", "action": "nfo_push"})
	if code != 200 || r["ok"] != true || r["nfo"] != "ABC-001.nfo" || r["empty_plot"] != false {
		t.Fatalf("nfo_push: %d %v", code, r)
	}
	changed := r["changed"].([]any)
	wantChanged := []string{"Overview", "Genres", "PremiereDate", "ProductionYear"}
	if len(changed) != len(wantChanged) {
		t.Fatalf("nfo_push changed: %v", changed)
	}
	for i, w := range wantChanged {
		if changed[i] != w {
			t.Fatalf("nfo_push changed: %v", changed)
		}
	}
	req, ok = e.up.lastReq(func(r upstreamReq) bool { return r.Method == "POST" && r.Path == "/Items/aaaa0001" })
	if !ok {
		t.Fatalf("nfo_push POST missing")
	}
	var pushed map[string]any
	if err := json.Unmarshal([]byte(req.Body), &pushed); err != nil {
		t.Fatalf("nfo_push body json: %v", err)
	}
	if pushed["Overview"] != "Line oneLine two & more" || pushed["PremiereDate"] != "2024-05-01T00:00:00.0000000Z" ||
		numInt(pushed["ProductionYear"]) != 2024 || pushed["Id"] != "aaaa0001" {
		t.Fatalf("nfo_push body: %v", pushed)
	}
	gi, _ := pushed["GenreItems"].([]any)
	if len(gi) != 2 || gi[0].(map[string]any)["Name"] != "Drama" || gi[1].(map[string]any)["Name"] != "Action" {
		t.Fatalf("nfo_push GenreItems: %v", pushed["GenreItems"])
	}
	// no nfo folder
	if code, r := e.postJSON("/api/emby/action", map[string]any{"id": "aaaa0002", "action": "nfo_push"}); code != 400 {
		t.Fatalf("nfo_push no nfo: %d %v", code, r)
	}

	// mdc_restart for item mapped via mdc_dir_map
	e.up.takeReqs()
	code, r = e.postJSON("/api/emby/action", map[string]any{"id": "aaaa0005", "action": "mdc_restart"})
	if code != 200 || r["ok"] != true || numInt(r["mdc_id"]) != 4 || numInt(r["code"]) != 200 {
		t.Fatalf("mdc_restart: %d %v", code, r)
	}
	req, ok = e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/api/tasks/4/restart" })
	if !ok || req.Method != "POST" {
		t.Fatalf("mdc_restart request: %+v ok=%v", req, ok)
	}
	if code, r := e.postJSON("/api/emby/action", map[string]any{"id": "aaaa0001", "action": "mdc_restart"}); code != 404 {
		t.Fatalf("mdc_restart no match: %d %v", code, r)
	}
	if code, r := e.postJSON("/api/emby/action", map[string]any{"id": "aaaa0001", "action": "bogus"}); code != 400 || r["error"] != "unknown action" {
		t.Fatalf("emby action unknown: %d %v", code, r)
	}
	if code, _ := e.postJSON("/api/emby/action", map[string]any{"id": "bad", "action": "refresh"}); code != 400 {
		t.Fatalf("emby action bad id: %d", code)
	}
}

func TestEmbyDisabledMode(t *testing.T) {
	e := newTestEnv(t, true)
	// point the config at a missing library.db to simulate a no-Emby setup
	e.srv.cfg.EmbyDB = filepath.Join(e.dir, "no-such-library.db")
	code, cap := e.getJSON("/api/capabilities")
	if code != 200 || cap["emby"] != false || cap["emby_up"] != false {
		t.Fatalf("capabilities: %d %v", code, cap)
	}
	code, d := e.getJSON("/api/emby/detail?id=aaaa0001")
	if code != 404 || !strings.Contains(store.PyStr(d["error"]), "未配置 Emby 数据库") {
		t.Fatalf("detail without emby db: %d %v", code, d)
	}
	code, p := e.getJSON("/api/emby/play?id=aaaa0001")
	if code != 404 || !strings.Contains(store.PyStr(p["error"]), "未配置 Emby 数据库") {
		t.Fatalf("play without emby db: %d %v", code, p)
	}
	code, its := e.getJSON("/api/emby/items?filter=all")
	if code != 200 || numInt(its["total"]) != 0 || !strings.Contains(store.PyStr(its["error"]), "未配置 Emby 数据库") {
		t.Fatalf("items without emby db: %d %v", code, its)
	}
	code, ov := e.getJSON("/api/emby/overview")
	if code != 200 || numInt(ov["total"]) != 0 || len(ov["libs"].([]any)) != 0 {
		t.Fatalf("overview without emby db: %d %v", code, ov)
	}
	code, hl := e.getJSON("/api/home/latest")
	if code != 200 || len(hl["items"].([]any)) != 0 {
		t.Fatalf("home latest without emby db: %d %v", code, hl)
	}
}

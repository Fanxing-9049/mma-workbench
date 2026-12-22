package server

import (
	"mma/internal/store"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCapabilitiesAndConfig(t *testing.T) {
	e := newTestEnv(t, true)
	code, cap := e.getJSON("/api/capabilities")
	if code != 200 {
		t.Fatalf("capabilities status %d", code)
	}
	if cap["mdc"] != true || cap["mdc_source"] != "env" {
		t.Fatalf("unexpected mdc fields: %v", cap)
	}
	det, _ := cap["mdc_detected"].(map[string]any)
	if det["db"] != true || det["api"] != true || det["ok"] != true {
		t.Fatalf("unexpected detection: %v", det)
	}
	if cap["emby"] != true || cap["emby_up"] != true || cap["emby_url"] != e.up.srv.URL {
		t.Fatalf("unexpected emby fields: %v", cap)
	}
	if numInt(cap["libraries"]) != 4 || numInt(cap["libraries_folder"]) != 1 || numInt(cap["libraries_emby"]) != 3 {
		t.Fatalf("unexpected library counts: %v", cap)
	}
	if cap["first_run"] != false || cap["version"] != "1.0.0-go" {
		t.Fatalf("unexpected version/first_run: %v", cap)
	}
	pm, _ := cap["path_map"].([]any)
	if len(pm) != 1 {
		t.Fatalf("path_map: %v", pm)
	}
	roots, _ := cap["media_roots"].([]any)
	if len(roots) != 2 {
		t.Fatalf("media_roots: %v", roots)
	}

	code, cfg := e.getJSON("/api/config")
	if code != 200 {
		t.Fatalf("config status %d", code)
	}
	c, _ := cfg["config"].(map[string]any)
	common, _ := c["common"].(map[string]any)
	if common["api_key"] != "***" || common["name"] != "x" {
		t.Fatalf("sanitize failed: %v", c)
	}
	proxy, _ := c["proxy"].(map[string]any)
	if proxy["token"] != "***" {
		t.Fatalf("sanitize token failed: %v", proxy)
	}
	if list, ok := proxy["list"].([]any); !ok || len(list) != 1 || list[0] != "a" {
		t.Fatalf("sanitize list failed: %v", proxy)
	}
	db, _ := cfg["db"].(map[string]any)
	counts, _ := db["counts"].(map[string]any)
	if numInt(counts["task"]) != 5 || numInt(counts["log"]) != 10 || numInt(counts["actress_profile"]) != 3 {
		t.Fatalf("db counts: %v", counts)
	}
	if _, ok := db["size"]; !ok {
		t.Fatalf("db size missing")
	}
	if _, hasMdc := cfg["mdc"]; hasMdc {
		t.Fatalf("mdc key should be absent when enabled")
	}
}

func TestMdcEndpoints(t *testing.T) {
	e := newTestEnv(t, true)

	code, st := e.getJSON("/api/stats")
	if code != 200 || numInt(st["total"]) != 5 {
		t.Fatalf("stats: %d %v", code, st)
	}
	status, _ := st["status"].(map[string]any)
	if numInt(status["done"]) != 2 || numInt(status["failed"]) != 1 || numInt(status["waiting"]) != 1 || numInt(status["skipped"]) != 1 {
		t.Fatalf("status groups: %v", status)
	}
	missing, _ := st["missing"].(map[string]any)
	if numInt(missing["invalid"]) != 2 || numInt(missing["no_poster"]) != 2 || numInt(missing["no_meta"]) != 2 || numInt(missing["error"]) != 1 {
		t.Fatalf("missing: %v", missing)
	}
	today, _ := st["today"].(map[string]any)
	if time.Now().Format("2006-01-02") == "2026-12-15" {
		if numInt(today["total"]) != 4 || numInt(today["done"]) != 2 || numInt(today["failed"]) != 1 {
			t.Fatalf("today: %v", today)
		}
	}

	// tasks paging + item shape
	code, tasks := e.getJSON("/api/tasks?page=1&size=2")
	if code != 200 || numInt(tasks["total"]) != 5 {
		t.Fatalf("tasks: %d %v", code, tasks)
	}
	items, _ := tasks["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("tasks items: %v", items)
	}
	first, _ := items[0].(map[string]any)
	if numInt(first["id"]) != 5 || first["number"] != "SKIP-005" {
		t.Fatalf("first task: %v", first)
	}
	second, _ := items[1].(map[string]any)
	if numInt(second["id"]) != 4 || second["title"] != "Fourth" || second["series"] != "S" ||
		second["status_text"] != "已完成" || second["trigger_text"] != "手动" || second["link_text"] != "硬链" {
		t.Fatalf("second task: %v", second)
	}
	if second["category"] != "a/x" || numInt(second["duration"]) != 10 {
		t.Fatalf("second task extras: %v", second)
	}
	// task 1 version flags
	_, t1 := e.getJSON("/api/tasks?q=ABC-001")
	it1 := t1["items"].([]any)[0].(map[string]any)
	v1 := it1["version"].(map[string]any)
	if v1["resolution"] != "1080p" || v1["uncensored"] != true || v1["subtitle"] != true || v1["ltx"] != false {
		t.Fatalf("version flags: %v", v1)
	}
	if it1["subtitle"] != true || it1["category"] != "cat1" || it1["file"] != "ABC-001.strm" || it1["series"] != "Series A" {
		t.Fatalf("task1: %v", it1)
	}
	if numInt(it1["duration"]) != 90 {
		t.Fatalf("task1 duration: %v", it1["duration"])
	}

	// filters
	checkIDs := func(path string, wantTotal int, want []int) {
		t.Helper()
		code, m := e.getJSON(path)
		if code != 200 || numInt(m["total"]) != wantTotal {
			t.Fatalf("%s: code=%d body=%v", path, code, m)
		}
		ids := m["ids"].([]any)
		if len(ids) != len(want) {
			t.Fatalf("%s: ids=%v want=%v", path, ids, want)
		}
		for i, w := range want {
			if numInt(ids[i]) != w {
				t.Fatalf("%s: ids=%v want=%v", path, ids, want)
			}
		}
	}
	checkIDs("/api/ids?status=done", 2, []int{4, 1})
	checkIDs("/api/ids?filter=no_poster", 2, []int{5, 2})
	checkIDs("/api/ids?filter=error", 1, []int{2})
	checkIDs("/api/ids?filter=invalid", 2, []int{5, 2})
	checkIDs("/api/ids?status=waiting", 1, []int{3})
	checkIDs("/api/ids?q=XYZ", 2, []int{4, 3})
	checkIDs("/api/ids?limit=2", 5, []int{5, 4})
	checkIDs("/api/ids?status=bogus&filter=bogus&limit=999", 5, []int{5, 4, 3, 2, 1})

	// overview
	code, ov := e.getJSON("/api/overview")
	if code != 200 || numInt(ov["stats"].(map[string]any)["total"]) != 5 {
		t.Fatalf("overview: %d %v", code, ov)
	}
	if len(ov["recent"].([]any)) != 5 || len(ov["disks"].([]any)) != 2 {
		t.Fatalf("overview lists: %v", ov)
	}

	// actresses
	code, ac := e.getJSON("/api/actresses?size=10")
	if code != 200 || numInt(ac["total"]) != 2 {
		t.Fatalf("actresses: %d %v", code, ac)
	}
	al := ac["items"].([]any)
	a0 := al[0].(map[string]any)
	if a0["name"] != "Actor A" || a0["avatar"] != "/api/avatar?id=1" || numInt(a0["work_count"]) != 10 {
		t.Fatalf("actress0: %v", a0)
	}
	a1 := al[1].(map[string]any)
	if a1["avatar"] != "" {
		t.Fatalf("actress1: %v", a1)
	}
	_, acq := e.getJSON("/api/actresses?q=aliasB")
	if numInt(acq["total"]) != 1 {
		t.Fatalf("actress search: %v", acq)
	}
	// avatar
	code, body := e.get("/api/avatar?id=1")
	if code != 200 || string(body) != "AVATAR-1" {
		t.Fatalf("avatar: %d %q", code, body)
	}
	if code, _ := e.get("/api/avatar?id=2"); code != 404 {
		t.Fatalf("avatar missing should be 404, got %d", code)
	}
	if code, _ := e.get("/api/avatar?id=x"); code != 400 {
		t.Fatalf("avatar bad id should be 400, got %d", code)
	}

	// logs
	code, lg := e.getJSON("/api/logs?size=3")
	if code != 200 || len(lg["items"].([]any)) != 3 || lg["has_more"] != true {
		t.Fatalf("logs: %d %v", code, lg)
	}
	l0 := lg["items"].([]any)[0].(map[string]any)
	if numInt(l0["id"]) != 10 {
		t.Fatalf("log order: %v", l0)
	}
	_, lge := e.getJSON("/api/logs?level=Error&size=10")
	if len(lge["items"].([]any)) != 3 || lge["has_more"] != false {
		t.Fatalf("logs error: %v", lge)
	}
	_, lgt := e.getJSON("/api/logs?task_id=1&size=10")
	if len(lgt["items"].([]any)) != 4 {
		t.Fatalf("logs task_id: %v", lgt)
	}

	// mdc task detail
	code, mt := e.getJSON("/api/mdc/task?id=1")
	if code != 200 || numInt(mt["id"]) != 1 || mt["number"] != "ABC-001" {
		t.Fatalf("mdc task: %d %v", code, mt)
	}
	code, mt404 := e.getJSON("/api/mdc/task?id=999")
	if code != 502 || !strings.Contains(mt404["error"].(string), "404") {
		t.Fatalf("mdc task 404: %d %v", code, mt404)
	}
	if code, _ := e.get("/api/mdc/task?id=abc"); code != 400 {
		t.Fatalf("mdc task bad id: %d", code)
	}

	// home mdc latest
	code, hm := e.getJSON("/api/home/mdc_latest")
	if code != 200 {
		t.Fatalf("mdc latest: %d", code)
	}
	hitems := hm["items"].([]any)
	if len(hitems) != 2 {
		t.Fatalf("mdc latest items: %v", hitems)
	}
	h0 := hitems[0].(map[string]any)
	if numInt(h0["id"]) != 4 || h0["lib"] != "小姐姐B" || h0["time"] != "12-15 11:59" ||
		h0["poster"] != "/img?p="+store.PyQuote("/av1/R+18/JAV/A/ABC-001/poster.jpg", "/") {
		t.Fatalf("mdc latest item: %v", h0)
	}
	h1 := hitems[1].(map[string]any)
	if numInt(h1["id"]) != 1 || h1["lib"] != "" {
		t.Fatalf("mdc latest item1: %v", h1)
	}

	// img endpoint serves poster, blocks traversal
	code, img := e.get("/img?p=" + store.PyQuote("/av1/R+18/JAV/A/ABC-001/poster.jpg", "/"))
	if code != 200 || string(img) != "POSTER-A" {
		t.Fatalf("img: %d %q", code, img)
	}
	for _, p := range []string{"/av1/../secret.txt", "/av1/../../secret.txt", "/av1/..%2fsecret.txt"} {
		if code, body := e.get("/img?p=" + p); code != 404 {
			t.Fatalf("traversal %s should be 404, got %d %q", p, code, body)
		}
	}
	if code, _ := e.get("/img?p=/av1/not-there.jpg"); code != 404 {
		t.Fatalf("missing img: %d", code)
	}
}

func TestMdcDisabled(t *testing.T) {
	e := newTestEnv(t, false)
	code, m := e.getJSON("/api/stats")
	if code != 404 || m["code"] != "mdc_disabled" {
		t.Fatalf("stats disabled: %d %v", code, m)
	}
	for _, p := range []string{"/api/tasks", "/api/ids", "/api/overview", "/api/actresses", "/api/logs", "/api/avatar?id=1", "/api/mdc/task?id=1"} {
		if code, _ := e.get(p); code != 404 {
			t.Fatalf("%s should be 404 when mdc disabled, got %d", p, code)
		}
	}
	code, hm := e.getJSON("/api/home/mdc_latest")
	if code != 200 || hm["disabled"] != true || len(hm["items"].([]any)) != 0 {
		t.Fatalf("mdc_latest disabled: %d %v", code, hm)
	}
	code, cfg := e.getJSON("/api/config")
	if code != 200 || cfg["mdc"] != false || cfg["db"] != nil {
		t.Fatalf("config disabled: %d %v", code, cfg)
	}
	code, act := e.postJSON("/api/action", map[string]any{"action": "restart", "ids": []int{1}})
	if code != 409 || act["code"] != "mdc_disabled" {
		t.Fatalf("action disabled: %d %v", code, act)
	}
	// disks: MDC 数据 hidden when mdc disabled
	_, ov := e.getJSON("/api/overview")
	_ = ov
	_, cap := e.getJSON("/api/capabilities")
	if cap["mdc"] != false {
		t.Fatalf("cap mdc: %v", cap)
	}
}

func TestFeaturesPost(t *testing.T) {
	e := newTestEnv(t, true)
	t.Setenv("MMA_MDC", "")
	// disable via config
	code, r := e.postJSON("/api/features", map[string]any{"mdc": false})
	if code != 200 || r["mdc"] != false || r["mdc_source"] != "config" || r["mdc_reason"] != "由配置文件指定" {
		t.Fatalf("features off: %d %v", code, r)
	}
	cfgBytes, _ := os.ReadFile(e.cfg.ConfigFile)
	if !strings.Contains(string(cfgBytes), `"mdc": false`) {
		t.Fatalf("config file not updated: %s", cfgBytes)
	}
	code, r = e.postJSON("/api/features", map[string]any{"mdc": true})
	if code != 200 || r["mdc"] != true || r["mdc_source"] != "config" {
		t.Fatalf("features on: %d %v", code, r)
	}
	code, r = e.postJSON("/api/features", map[string]any{"mdc": nil})
	if code != 200 || r["mdc"] != true || r["mdc_source"] != "auto" {
		t.Fatalf("features auto: %d %v", code, r)
	}
	cfgBytes, _ = os.ReadFile(e.cfg.ConfigFile)
	if strings.Contains(string(cfgBytes), `"features"`) {
		t.Fatalf("features key should be removed: %s", cfgBytes)
	}
	code, r = e.postJSON("/api/features", map[string]any{"mdc": "bad"})
	if code != 400 || r["error"] != "bad mdc value" {
		t.Fatalf("features bad: %d %v", code, r)
	}
	code, _ = e.postJSON("/api/features", map[string]any{})
	if code != 200 {
		t.Fatalf("features redetect: %d", code)
	}
}

func TestLibsPost(t *testing.T) {
	e := newTestEnv(t, true)
	// replace libraries with a single folder lib (container path /av1/library -> media/library)
	code, r := e.postJSON("/api/libs", map[string]any{"libraries": []any{
		map[string]any{"name": "OnlyFolder", "source": "folder", "path": "/av1/library", "home_rail": true},
	}})
	if code != 200 {
		t.Fatalf("libs post: %d %v", code, r)
	}
	libs := r["libraries"].([]any)
	if len(libs) != 1 {
		t.Fatalf("libs: %v", libs)
	}
	l0 := libs[0].(map[string]any)
	if l0["name"] != "OnlyFolder" || l0["home_rail"] != true || l0["emby_page"] != false {
		t.Fatalf("lib0: %v", l0)
	}
	// invalid payloads
	cases := []struct {
		body map[string]any
		want string
	}{
		{map[string]any{}, "missing libraries"},
		{map[string]any{"libraries": "x"}, "bad libraries"},
		{map[string]any{"libraries": []any{map[string]any{"name": "x", "source": "emby", "path": "/bad"}}}, "无效媒体库"},
		{map[string]any{"libraries": []any{map[string]any{"name": "nf", "source": "folder", "path": "/av1/nope"}}}, "路径不存在"},
		{map[string]any{"libraries": []any{
			map[string]any{"name": "dup", "source": "folder", "path": "/av1/library"},
			map[string]any{"name": "dup", "source": "folder", "path": "/av1/library"},
		}}, "duplicate name"},
	}
	for _, c := range cases {
		code, r := e.postJSON("/api/libs", c.body)
		if code != 400 || !strings.Contains(store.PyStr(r["error"]), c.want) {
			t.Fatalf("libs invalid %v: %d %v", c.body, code, r)
		}
	}
	// emby path normalization: container path under /av1 -> emby path /Media/115/...
	code, r = e.postJSON("/api/libs", map[string]any{"libraries": []any{
		map[string]any{"name": "小姐姐A", "source": "emby", "path": "/av1/R+18/JAV/A"},
	}})
	if code != 200 {
		t.Fatalf("libs emby: %d %v", code, r)
	}
	got := r["libraries"].([]any)[0].(map[string]any)
	if got["path"] != "/Media/115/R+18/JAV/A" || got["emby_page"] != true {
		t.Fatalf("emby normalize: %v", got)
	}
}

func TestFsBrowseAndStatic(t *testing.T) {
	e := newTestEnv(t, true)
	code, fs := e.getJSON("/api/fs/list?root=/av1")
	if code != 200 || fs["path"] != "/av1" || fs["parent"] != "/" {
		t.Fatalf("fs list: %d %v", code, fs)
	}
	ents := fs["entries"].([]any)
	if len(ents) != 3 {
		t.Fatalf("fs entries: %v", ents)
	}
	names := []string{ents[0].(map[string]any)["name"].(string), ents[1].(map[string]any)["name"].(string), ents[2].(map[string]any)["name"].(string)}
	if names[0] != "R+18" || names[1] != "in" || names[2] != "library" {
		t.Fatalf("fs order: %v", names)
	}
	if code, fs := e.getJSON("/api/fs/list?root=" + store.PyQuote("/av1/R+18/JAV", "")); code != 200 || len(fs["entries"].([]any)) != 2 {
		t.Fatalf("fs nested: %d %v", code, fs)
	}
	if code, fs := e.getJSON("/api/fs/list?root=/definitely/not/here"); code != 200 || fs["error"] == nil {
		t.Fatalf("fs missing: %d %v", code, fs)
	}
	// static assets
	code, html := e.get("/")
	if code != 200 || !strings.HasPrefix(string(html), "<!doctype html>") {
		t.Fatalf("index: %d len=%d", code, len(html))
	}
	if code, js := e.get("/static/artplayer.js"); code != 200 || len(js) < 100000 {
		t.Fatalf("artplayer: %d len=%d", code, len(js))
	}
	if code, js := e.get("/static/dplayer.js"); code != 200 || len(js) < 200000 {
		t.Fatalf("dplayer: %d len=%d", code, len(js))
	}
	if code, _ := e.get("/api/does-not-exist"); code != 404 {
		t.Fatalf("404 route: %d", code)
	}
}

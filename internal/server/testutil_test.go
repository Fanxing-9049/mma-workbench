package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	_ "modernc.org/sqlite"
)

type upstreamReq struct {
	Method, Path, RawQuery, UA, Token, ContentType, Body, Range string
}

// fakeUpstream emulates Emby, the MDC backend, strm302 and the 115 CDN in one httptest server.
type fakeUpstream struct {
	srv        *httptest.Server
	mu         sync.Mutex
	reqs       []upstreamReq
	cdnBytes   []byte
	staleHits  int
	primaryHit int
}

func (f *fakeUpstream) takeReqs() []upstreamReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.reqs
	f.reqs = nil
	return out
}

func (f *fakeUpstream) lastReq(match func(upstreamReq) bool) (upstreamReq, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.reqs) - 1; i >= 0; i-- {
		if match(f.reqs[i]) {
			return f.reqs[i], true
		}
	}
	return upstreamReq{}, false
}

func jsonResp(w http.ResponseWriter, code int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(code)
	w.Write(b)
}

func newFakeUpstream() *fakeUpstream {
	cdn := []byte(strings.Repeat("0123456789ABCDEF", 64)) // 1 KiB
	copy(cdn, []byte{0, 0, 0, 0x1c, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0})
	f := &fakeUpstream{cdnBytes: cdn}
	mux := http.NewServeMux()
	mux.HandleFunc("/", f.handle)
	f.srv = httptest.NewServer(mux)
	return f
}

func (f *fakeUpstream) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs = append(f.reqs, upstreamReq{
		Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery,
		UA: r.Header.Get("User-Agent"), Token: r.Header.Get("X-Emby-Token"),
		ContentType: r.Header.Get("Content-Type"), Body: string(body), Range: r.Header.Get("Range"),
	})
	f.mu.Unlock()
	p := r.URL.Path
	switch {
	case p == "/System/Info":
		jsonResp(w, 200, map[string]any{"Id": "srv-1", "ServerName": "FakeEmby"})
	case p == "/Users":
		jsonResp(w, 200, []any{map[string]any{"Id": "user-1", "Name": "tester"}})
	case strings.HasPrefix(p, "/Users/user-1/Items/"):
		id := strings.TrimPrefix(p, "/Users/user-1/Items/")
		ticks := 0
		if id == "aaaa0001" {
			ticks = 123456
		}
		jsonResp(w, 200, map[string]any{"Id": id, "UserData": map[string]any{"PlaybackPositionTicks": ticks}})
	case strings.HasSuffix(p, "/PlaybackInfo"):
		jsonResp(w, 200, map[string]any{
			"MediaSources": []any{map[string]any{
				"Id": "ms-1", "Container": "mkv", "RunTimeTicks": 72000000000,
				"MediaStreams": []any{
					map[string]any{"Type": "Video", "Codec": "h264", "Width": 1920, "Height": 1080},
					map[string]any{"Type": "Audio", "Codec": "aac"},
				},
			}},
			"PlaySessionId": "sess-1",
		})
	case strings.HasSuffix(p, "/Images/Primary"):
		f.mu.Lock()
		f.primaryHit++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		if strings.Contains(r.URL.RawQuery, "maxHeight=420") {
			w.Write([]byte("EMBY-PRIMARY-THUMB"))
		} else {
			w.Write([]byte("EMBY-PRIMARY"))
		}
	case strings.HasSuffix(p, "/Images/Backdrop"):
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("EMBY-BACKDROP"))
	case strings.HasSuffix(p, "/Refresh"):
		w.WriteHeader(204)
	case strings.HasPrefix(p, "/Items/") && r.Method == http.MethodPost:
		w.WriteHeader(204)
	case p == "/Sessions/Playing/Progress" || p == "/Sessions/Playing/Stopped":
		w.WriteHeader(204)
	// ---- MDC backend ----
	case p == "/api/tasks" && r.Method == http.MethodGet:
		jsonResp(w, 200, map[string]any{"tasks": []any{}})
	case p == "/api/tasks/retranslate" || p == "/api/tasks/reorganize":
		jsonResp(w, 200, map[string]any{"ok": true, "path": p})
	case strings.HasPrefix(p, "/api/tasks/"):
		rest := strings.TrimPrefix(p, "/api/tasks/")
		parts := strings.Split(rest, "/")
		if len(parts) == 1 {
			if r.Method == http.MethodDelete {
				jsonResp(w, 200, map[string]any{"deleted_task_count": 1, "total_count": 2})
				return
			}
			if parts[0] == "999" {
				jsonResp(w, 404, map[string]any{"error": "not found"})
				return
			}
			id, _ := strconv.Atoi(parts[0])
			jsonResp(w, 200, map[string]any{"id": id, "number": "ABC-001", "title": "Title One", "prev": map[string]any{"id": 2}, "next": nil})
			return
		}
		if len(parts) == 2 {
			if parts[0] == "999" {
				jsonResp(w, 404, map[string]any{"error": "not found"})
				return
			}
			jsonResp(w, 200, map[string]any{"ok": true, "action": parts[1]})
			return
		}
		w.WriteHeader(404)
	// ---- strm302 + CDN ----
	case strings.HasPrefix(p, "/api/strm302/"):
		if r.Header.Get("User-Agent") != cdnUA {
			w.WriteHeader(403)
			return
		}
		pick := r.URL.Query().Get("pickcode")
		loc := "http://" + r.Host + "/cdn/file.mp4"
		if pick == "badpick" {
			f.mu.Lock()
			f.staleHits++
			n := f.staleHits
			f.mu.Unlock()
			if n == 1 {
				loc = "http://" + r.Host + "/cdn/file.mp4?token=old"
			} else {
				loc = "http://" + r.Host + "/cdn/file.mp4?token=new"
			}
		}
		w.Header().Set("Location", loc)
		w.WriteHeader(302)
	case p == "/cdn/file.mp4":
		if r.Header.Get("User-Agent") != cdnUA {
			w.WriteHeader(403)
			return
		}
		if r.URL.Query().Get("token") == "old" {
			w.WriteHeader(403)
			return
		}
		f.serveCDN(w, r)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeUpstream) serveCDN(w http.ResponseWriter, r *http.Request) {
	data := f.cdnBytes
	size := int64(len(data))
	start, end, code := int64(0), size-1, 200
	if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
		spec := strings.TrimSpace(strings.Split(rng[6:], ",")[0])
		a, b, _ := strings.Cut(spec, "-")
		if a == "" {
			if n, err := strconv.ParseInt(b, 10, 64); err == nil {
				start = size - n
				if start < 0 {
					start = 0
				}
			}
		} else if v, err := strconv.ParseInt(a, 10, 64); err == nil {
			start = v
			if b != "" {
				if e, err := strconv.ParseInt(b, 10, 64); err == nil && e < size-1 {
					end = e
				}
			}
		}
		code = 206
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
	if code == 206 {
		w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10)+"/"+strconv.FormatInt(size, 10))
	}
	w.WriteHeader(code)
	w.Write(data[start : end+1])
}

// ---- test fixtures ----

type testEnv struct {
	t          *testing.T
	dir        string
	mediaDir   string
	dataDir    string
	cfg        Config
	srv        *Server
	up         *fakeUpstream
	httpSrv    *httptest.Server
	mdcDBPath  string
	embyDBPath string
}

func writeFile(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func newTestEnv(t *testing.T, mdcEnabled bool) *testEnv {
	t.Helper()
	dir := t.TempDir()
	mediaDir := filepath.Join(dir, "media")
	dataDir := filepath.Join(dir, "data")
	actorPhotos := filepath.Join(dir, "actor_photos")
	up := newFakeUpstream()
	t.Cleanup(up.srv.Close)

	// --- media files (container path /av1/ maps to mediaDir) ---
	jav := filepath.Join(mediaDir, "R+18", "JAV")
	writeFile(t, filepath.Join(jav, "A", "ABC-001", "ABC-001.strm"), []byte(up.srv.URL+"/api/strm302/play?pickcode=abc123\n"))
	writeFile(t, filepath.Join(jav, "A", "ABC-001", "ABC-001-1080p.mp4"), []byte("mp4-1080p-bytes"))
	writeFile(t, filepath.Join(jav, "A", "ABC-001", "ABC-001-4K.mp4"), []byte("mp4-4k-bytes-longer"))
	writeFile(t, filepath.Join(jav, "A", "ABC-001", "ABC-001.nfo"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<movie>
  <title>NFO Title A</title>
  <plot>Line one<br/>Line two &amp; more</plot>
  <outline>Outline A</outline>
  <studio>Studio A</studio>
  <year>2024</year>
  <premiered>2024-05-01</premiered>
  <runtime>120</runtime>
  <num>ABC-001</num>
  <tag>Tag1</tag><tag> Tag2 </tag>
  <genre>Drama</genre><genre>Action</genre>
  <actor><name>Actor A</name></actor><actor><name>Actor B</name></actor>
</movie>`))
	writeFile(t, filepath.Join(jav, "A", "ABC-001", "poster.jpg"), []byte("POSTER-A"))
	writeFile(t, filepath.Join(jav, "A", "ABC-001", "fanart.jpg"), []byte("FANART-A"))
	writeFile(t, filepath.Join(jav, "A", "ABC-002", "ABC-002.mp4"), []byte("mp4-abc002"))
	writeFile(t, filepath.Join(jav, "A", "ABC-002", "poster.jpg"), []byte("POSTER-B"))
	writeFile(t, filepath.Join(jav, "B", "ABC-001", "ABC-001.mp4"), []byte("mp4-abc001-b"))
	writeFile(t, filepath.Join(mediaDir, "R+18", "大洋马", "ABC-003", "ABC-003.strm"), []byte(up.srv.URL+"/api/strm302/play?pickcode=abc123"))
	writeFile(t, filepath.Join(mediaDir, "R+18", "大洋马", "ABC-003", "poster.jpg"), []byte("POSTER-C"))
	writeFile(t, filepath.Join(jav, "B", "XYZ-004", "XYZ-004.strm"), []byte(up.srv.URL+"/api/strm302/play?pickcode=badpick"))
	writeFile(t, filepath.Join(mediaDir, "in", "XYZ-004.mkv"), []byte("source-file"))
	writeFile(t, filepath.Join(mediaDir, "in", "ABC-001.mkv"), []byte("source-file-1"))
	// secret file outside the mapped root (for traversal test)
	writeFile(t, filepath.Join(dir, "secret.txt"), []byte("TOP-SECRET"))
	// actor photos
	writeFile(t, filepath.Join(actorPhotos, "p1.jpg"), []byte("AVATAR-1"))

	// --- folder library root (not under /av1; a host path folder library) ---
	libRoot := filepath.Join(mediaDir, "library")
	writeFile(t, filepath.Join(libRoot, "FolderA", "x.mp4"), []byte(strings.Repeat("A", 1000)))
	writeFile(t, filepath.Join(libRoot, "FolderA", "x.nfo"), []byte(`<movie><title>Folder A Title</title><plot>Folder plot</plot><year>2020</year></movie>`))
	writeFile(t, filepath.Join(libRoot, "FolderA", "poster.jpg"), []byte("POSTER-FA"))
	writeFile(t, filepath.Join(libRoot, "FolderA", "fanart.jpg"), []byte("FANART-FA"))
	writeFile(t, filepath.Join(libRoot, "FolderA", "ABC-123-1080p.mp4"), []byte("v1080"))
	writeFile(t, filepath.Join(libRoot, "FolderA", "ABC-123-4K.mp4"), []byte("v4k"))
	writeFile(t, filepath.Join(libRoot, "FolderA", "sub", "ignored.mp4"), []byte("should-not-scan"))
	writeFile(t, filepath.Join(libRoot, "FolderB", "y.mkv"), []byte(strings.Repeat("B", 2000)))
	writeFile(t, filepath.Join(libRoot, "FolderB", "y.strm"), []byte(up.srv.URL+"/api/strm302/play?pickcode=abc123"))
	writeFile(t, filepath.Join(libRoot, "FolderB", "poster.png"), []byte("POSTER-FB"))
	writeFile(t, filepath.Join(libRoot, "FolderC", "z.strm"), []byte(up.srv.URL+"/api/strm302/play?pickcode=abc123"))
	writeFile(t, filepath.Join(libRoot, "FolderC", "z.nfo"), []byte(`<movie><title>Zed</title><plot></plot><genre>G1</genre></movie>`))

	// --- MDC config.json (sanitize test) ---
	mdcCfg := filepath.Join(dir, "mdc_config.json")
	writeFile(t, mdcCfg, []byte(`{"common":{"api_key":"secret","name":"x"},"proxy":{"token":"t","list":["a"]}}`))

	// --- databases ---
	mdcDB := filepath.Join(dir, "mdc_ng.db")
	buildMDCDB(t, mdcDB)
	embyDB := filepath.Join(dir, "emby_library.db")
	buildEmbyDB(t, embyDB)
	authDB := filepath.Join(dir, "emby_auth.db")
	psDB := filepath.Join(dir, "ps.db")
	buildAuxDBs(t, authDB, psDB)

	// --- config json: one folder library + one emby library ---
	writeFile(t, filepath.Join(dataDir, "mma_config.json"), []byte(`{"libraries":[
      {"name":"FolderLib","source":"folder","path":"/av1/library","home_rail":true,"emby_page":false},
      {"name":"小姐姐A","source":"emby","path":"/Media/115/R+18/JAV/A","home_rail":true,"emby_page":true},
      {"name":"小姐姐B","source":"emby","path":"/Media/115/R+18/JAV/B","home_rail":false,"emby_page":true},
      {"name":"洋马","source":"emby","path":"/Media/115/R+18/大洋马","home_rail":false,"emby_page":true}
    ]}`))

	mdcFlag := "1"
	if !mdcEnabled {
		mdcFlag = "0"
	}
	t.Setenv("MMA_MDC", mdcFlag)

	cfg := Config{
		Version: "1.0.0-go", Port: 0, Host: "127.0.0.1", AppDir: dir, DataDir: dataDir,
		ConfigFile: filepath.Join(dataDir, "mma_config.json"), ProgressFile: filepath.Join(dataDir, "progress.json"),
		MdcDB: mdcDB, MdcAPI: up.srv.URL, ActorPhotos: actorPhotos, MdcConfig: mdcCfg,
		PathMap: []PathMapEntry{{Container: "/av1/", Host: filepath.ToSlash(mediaDir) + "/"}},
		Disks:   []DiskEntry{{Name: "115 媒体库", Host: filepath.ToSlash(mediaDir)}, {Name: "MDC 数据", Host: filepath.ToSlash(mediaDir)}},
		EmbyURL: up.srv.URL, EmbyDB: embyDB, EmbyAuthDB: authDB, PsDB: psDB,
		EmbyMediaPrefix: "/Media/115/", EmbyMediaHost: filepath.ToSlash(mediaDir) + "/",
		ProxyAllow: map[string]bool{}, NoEmby: false,
	}
	s := New(cfg)
	s.ResolveFeatures()
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(func() {
		ts.Close()
		s.Close()
	})
	return &testEnv{t: t, dir: dir, mediaDir: mediaDir, dataDir: dataDir, cfg: cfg, srv: s, up: up, httpSrv: ts,
		mdcDBPath: mdcDB, embyDBPath: embyDB}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func buildMDCDB(t *testing.T, p string) {
	t.Helper()
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
create table task(id integer primary key, number text, title text, actors text, parse_result text,
 image_result text, metadata text, status integer, trigger integer, link_mode integer,
 error_message text, target_path text, source_path text, target_dir text,
 started_at text, end_at text, created_at text);
create table log(id integer primary key, task_id integer, stage text, level text, message text);
create table actress_profile(id integer primary key, canonical_name text, aliases text, work_count integer,
 avatar_path text, visibility text);
create table manual_job(id integer primary key);
create table wash_record(id integer primary key);
`)
	if err != nil {
		t.Fatal(err)
	}
	insertTask := func(id int, number, title, actors, parse, img, meta string, status, trig, link int, errMsg, target, source, started, end, created string) {
		_, err := db.Exec(`insert into task values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, number, title, actors, parse, img, meta, status, trig, link, errMsg, target, source, "", started, end, created)
		if err != nil {
			t.Fatal(err)
		}
	}
	const P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	insertTask(1, "ABC-001", "Title One", "Actor A",
		`{"category":{"JP":"cat1"},"extra_meta":{"resolution":"_1080p","is_uncensored":true,"has_subtitle":true,"is_ltx":false,"part":"","is_censored":false,"is_uncensored_leak":false,"is_uncensored_hack":false}}`,
		`{"poster":"/av1/R+18/JAV/A/ABC-001/poster.jpg"}`,
		`{"Title":"Title One","Series":"Series A"}`,
		2, 0, 0, "", "/av1/R+18/JAV/A/ABC-001/ABC-001.strm", "/av1/in/ABC-001.mkv",
		"2026-12-15T10:00:00", "2026-12-15T10:01:30", "2026-12-15T09:59:00")
	insertTask(2, "ABC-002", "", "", `{}`, `{}`, "", -1, 1, 1, "boom",
		"/av1/R+18/JAV/A/ABC-002/ABC-002.mp4", "/av1/in/ABC-002.mkv", "2026-12-15T11:00:00", "", "2026-12-15T10:59:00")
	insertTask(3, "XYZ-003", "Third", "Actor B", `{}`,
		`{"poster":"/av1/R+18/JAV/A/ABC-001/poster.jpg"}`, `{"Title":"Third"}`, 0, 0, 2, "",
		P+"A/XYZ-003/y.strm", "/av1/in/XYZ-003.mkv", "2026-12-01T08:00:00", "2026-12-01T08:02:00", "2026-12-01T07:59:00")
	insertTask(4, "XYZ-004", "Fourth", "Actor C", `{"category":{"a":{"b":"x"}}}`,
		`{"poster":"/av1/R+18/JAV/A/ABC-001/poster.jpg"}`, `{"Series":"S"}`, 2, 0, 0, "",
		P+"B/XYZ-004/XYZ-004.strm", "/av1/in/XYZ-004.mkv", "2026-12-15T12:00:00", "2026-12-15T12:00:10", "2026-12-15T11:59:00")
	insertTask(5, "SKIP-005", "Skipped", "", `{}`, `{}`, "", 5, 0, 3, "",
		"/av1/R+18/JAV/A/ABC-005/x.strm", "/av1/in/SKIP-005.mkv", "2026-12-15T13:00:00", "", "2026-12-15T12:59:00")
	for i := 1; i <= 10; i++ {
		lvl := []string{"Info", "Warn", "Error"}[i%3]
		if _, err := db.Exec("insert into log values(?,?,?,?,?)", i, i%3, "scrape", lvl, "msg "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`insert into actress_profile values(1,'Actor A','aliasA',10,'/x/p1.jpg','active'),
		(2,'Actor B','aliasB',5,'','active'),(3,'Hidden','',1,'','hidden')`); err != nil {
		t.Fatal(err)
	}
}

func buildEmbyDB(t *testing.T, p string) {
	t.Helper()
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
create table MediaItems(Id text primary key, Name text, Path text, Overview text, ProductionYear integer,
 PremiereDate integer, RunTimeTicks integer, Images text, Width integer, Height integer, Size integer,
 Container text, DateCreated integer, type integer);
`)
	if err != nil {
		t.Fatal(err)
	}
	ins := func(id, name, path, overview string, year, prem, rt int64, images string, w, h, size int, container string, created int64) {
		_, err := db.Exec(`insert into MediaItems values(?,?,?,?,?,?,?,?,?,?,?,?,?,5)`,
			id, name, path, overview, year, prem, rt, images, w, h, size, container, created)
		if err != nil {
			t.Fatal(err)
		}
	}
	ins("aaaa0001", "ABC-001", "/Media/115/R+18/JAV/A/ABC-001/ABC-001.strm", "Plot A", 2024, 1704067200, 72000000000,
		"|/Media/115/R+18/JAV/A/ABC-001/poster.jpg*1*Primary|/Media/115/R+18/JAV/A/ABC-001/fanart.jpg*1*Backdrop",
		1920, 1080, 123456, "strm", 1765000000)
	ins("aaaa0002", "ABC-002", "/Media/115/R+18/JAV/A/ABC-002/ABC-002.mp4", "", 0, 0, 0, "", 0, 0, 0, "", 1764000000)
	ins("aaaa0003", "ABC-003", "/Media/115/R+18/大洋马/ABC-003/ABC-003.strm", "Plot C", 2023, 0, 0,
		"|/Media/115/R+18/大洋马/ABC-003/poster.jpg*1*Primary", 1280, 720, 555, "strm", 1766000000)
	ins("aaaa0004", "ABC-001", "/Media/115/R+18/JAV/B/ABC-001/ABC-001.mp4", "Plot B", 2022, 0, 0, "", 0, 0, 0, "", 1763000000)
	ins("aaaa0005", "XYZ-004", "/Media/115/R+18/JAV/B/XYZ-004/XYZ-004.strm", "Plot D", 2021, 0, 0, "", 0, 0, 0, "", 1767000000)
}

func buildAuxDBs(t *testing.T, authDB, psDB string) {
	t.Helper()
	db, err := sql.Open("sqlite", authDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table Tokens_2(UserId integer, IsActive integer, DateLastActivityInt integer, AccessToken text)`); err != nil {
		t.Fatal(err)
	}
	db.Exec(`insert into Tokens_2 values(1,1,100,'user-token-xyz'),(1,1,50,'old-token')`)
	db.Close()
	db2, err := sql.Open("sqlite", psDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Exec(`create table settings(key text, value text)`); err != nil {
		t.Fatal(err)
	}
	db2.Exec(`insert into settings values('emby_api_key','api-key-123')`)
	db2.Close()
}

// ---- HTTP helpers ----

func (e *testEnv) get(path string) (int, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.httpSrv.URL+path, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *testEnv) getJSON(path string) (int, map[string]any) {
	e.t.Helper()
	code, b := e.get(path)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		e.t.Fatalf("GET %s: bad json (%d): %s", path, code, string(b))
	}
	return code, m
}

func (e *testEnv) postJSON(path string, body any) (int, map[string]any) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(e.httpSrv.URL+path, "application/json", strings.NewReader(string(b)))
	if err != nil {
		e.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

func (e *testEnv) postRaw(path string, body any) (int, []byte) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(e.httpSrv.URL+path, "application/json", strings.NewReader(string(b)))
	if err != nil {
		e.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (e *testEnv) getWithHeaders(path string, hdr map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.httpSrv.URL+path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

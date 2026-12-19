package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	playlistPrefixRe = regexp.MustCompile(`^([A-Za-z0-9]+)-`)
	hexIDRe          = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
	digitIDRe        = regexp.MustCompile(`^\d{1,12}$`)
)

// Version describes one playable variant (file or strm) of an Emby item.
type Version struct {
	ID      string `json:"id"`
	File    string `json:"file"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Current bool   `json:"current"`
}

type homeLatestCache struct {
	at    time.Time
	ts    float64
	sid   string
	items []map[string]any
}

type homeLibCache struct {
	t     time.Time
	items []map[string]any
}

type homeMdcCache struct {
	at    time.Time
	ts    float64
	items []map[string]any
}

type itemsCacheEntry struct {
	t       time.Time
	payload []byte
}

type verCacheEntry struct {
	at       time.Time
	seq      int64
	versions []Version
}

type embyOverviewCache struct {
	data map[string]any
}

func unixFloat(t time.Time) float64 {
	return float64(t.UnixNano()) / 1e9
}

func numInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int64:
		return int(t)
	case int:
		return t
	case json.Number:
		n, _ := t.Int64()
		return int(n)
	}
	return 0
}

func numInt64(v any) int64 {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case json.Number:
		n, _ := t.Int64()
		return n
	}
	return 0
}

// ---- Emby auth / API helpers ----

func (s *Server) embyToken() string {
	s.embyTokenMu.Lock()
	defer s.embyTokenMu.Unlock()
	if s.embyTokenSet && time.Since(s.embyTokenAt) < 600*time.Second {
		return s.embyTokenV
	}
	tok := ""
	if db, err := s.openRO(s.cfg.PsDB); err == nil {
		var v sql.NullString
		if err := db.QueryRow("select value from settings where key='emby_api_key'").Scan(&v); err == nil && v.Valid {
			tok = v.String
		}
	}
	s.embyTokenV, s.embyTokenAt, s.embyTokenSet = tok, time.Now(), true
	return tok
}

// embyUp probes /System/Info with a 2s timeout, cached for 30s.
func (s *Server) embyUp() bool {
	if s.cfg.NoEmby {
		return false
	}
	s.embyUpMu.Lock()
	defer s.embyUpMu.Unlock()
	if s.embyUpSet && time.Since(s.embyUpAt) < 30*time.Second {
		return s.embyUpV
	}
	ok := false
	if _, _, err := s.embyAPI("GET", "/System/Info", nil, nil, 2*time.Second); err == nil {
		ok = true
	}
	s.embyUpV, s.embyUpAt, s.embyUpSet = ok, time.Now(), true
	return ok
}

func (s *Server) embyServerID() string {
	if s.cfg.NoEmby {
		return ""
	}
	s.embySIDMu.Lock()
	defer s.embySIDMu.Unlock()
	if s.embySIDV != "" {
		return s.embySIDV
	}
	if s.embySIDSet && time.Since(s.embySIDAt) < 30*time.Second {
		return ""
	}
	v := ""
	if _, d, err := s.embyJSON("GET", "/System/Info", nil, nil, 2*time.Second); err == nil {
		if m, ok := d.(map[string]any); ok {
			v = orEmpty(m["Id"])
		}
	}
	s.embySIDV, s.embySIDAt, s.embySIDSet = v, time.Now(), true
	return v
}

func (s *Server) embyUserID() string {
	s.embyUIDMu.Lock()
	defer s.embyUIDMu.Unlock()
	if s.embyUIDV != "" {
		return s.embyUIDV
	}
	if _, d, err := s.embyJSON("GET", "/Users", nil, nil, 10*time.Second); err == nil {
		if arr, ok := d.([]any); ok && len(arr) > 0 {
			if m, ok := arr[0].(map[string]any); ok {
				s.embyUIDV = orEmpty(m["Id"])
			}
		}
	}
	return s.embyUIDV
}

// embyUserToken reads the active user session token from authentication.db
// (API keys cannot report playback progress).
func (s *Server) embyUserToken() string {
	s.embyUTokMu.Lock()
	defer s.embyUTokMu.Unlock()
	if s.embyUTokSet && time.Since(s.embyUTokAt) < 60*time.Second {
		return s.embyUTokV
	}
	tok := ""
	if db, err := s.openRO(s.cfg.EmbyAuthDB); err == nil {
		var v sql.NullString
		if err := db.QueryRow("select AccessToken from Tokens_2 where UserId=1 and IsActive=1 order by DateLastActivityInt desc limit 1").Scan(&v); err == nil && v.Valid {
			tok = v.String
		}
	}
	if tok == "" {
		tok = s.embyToken()
	}
	s.embyUTokV, s.embyUTokAt, s.embyUTokSet = tok, time.Now(), true
	return tok
}

// ---- Emby DB helpers ----

func (s *Server) itemRow(iid string) map[string]any {
	db, err := s.embyDB()
	if err != nil {
		return nil
	}
	rows, err := queryMaps(db, "select Id,Name,Path,Overview,ProductionYear,PremiereDate,RunTimeTicks,Images,Width,Height,Size,Container from MediaItems where Id=?", iid)
	if err != nil || len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func (s *Server) mediaHostFile(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "/Media/") {
		return s.embyHost(p)
	}
	if hp := s.hostPath(p); hp != "" {
		return hp
	}
	return p
}

// imagesLocal parses Emby's Images column ("path*...*Kind|...") and keeps existing local files.
func (s *Server) imagesLocal(row map[string]any) map[string]string {
	out := map[string]string{}
	for _, seg := range strings.Split(mapStr(row, "Images"), "|") {
		parts := strings.Split(seg, "*")
		if len(parts) < 3 {
			continue
		}
		p, kind := parts[0], parts[2]
		hp := s.mediaHostFile(p)
		if hp != "" && fileExists(hp) {
			if _, exists := out[kind]; !exists {
				out[kind] = hp
			}
		}
	}
	return out
}

// itemVersions mirrors item_versions(iid, row): same-dir videos/strm plus same-name copies elsewhere.
func (s *Server) itemVersions(iid string, row map[string]any) []Version {
	s.verMu.Lock()
	if e, ok := s.verMap[iid]; ok && time.Since(e.at) < 300*time.Second {
		cp := append([]Version(nil), e.versions...)
		s.verMu.Unlock()
		return cp
	}
	s.verMu.Unlock()
	if row == nil {
		row = s.itemRow(iid)
	}
	if row == nil {
		return []Version{}
	}
	out := []Version{}
	seen := map[string]bool{}
	primaryHP := s.mediaHostFile(mapStr(row, "Path"))
	add := func(vid, hp string, w, h int, size int64, labelHint string) {
		if hp == "" {
			return
		}
		rp := realPath(hp)
		if seen[rp] || !fileExists(rp) {
			return
		}
		seen[rp] = true
		fn := pyBasename(rp)
		lab := labelHint
		if lab == "" {
			lab = verLabel(fn, w, h)
		}
		low := strings.ToLower(fn)
		if size == 0 && !strings.HasSuffix(low, ".strm") {
			size = fileSize(rp)
		}
		kind := "local"
		if strings.HasSuffix(low, ".strm") {
			kind = "strm"
		}
		rec := Version{ID: vid, File: fn, Label: lab, Kind: kind, Size: size, Width: w, Height: h}
		for i, ex := range out {
			if ex.Label == lab {
				if ex.Kind == "strm" && kind != "strm" {
					out[i] = rec
				}
				return
			}
		}
		out = append(out, rec)
	}
	folder := pyDirname(primaryHP)
	primaryFn := pyBasename(primaryHP)
	if folder != "" && dirExists(folder) {
		if ents, err := os.ReadDir(folder); err == nil {
			names := make([]string, 0, len(ents))
			for _, e := range ents {
				names = append(names, e.Name())
			}
			sort.Strings(names)
			for _, f := range names {
				if !hasVideoExt(f) {
					continue
				}
				var sz int64
				if f == primaryFn {
					sz, _ = mapInt64(row, "Size")
				}
				add(mapStr(row, "Id"), filepath.Join(folder, f), numInt(row["Width"]), numInt(row["Height"]), sz, "")
			}
		}
	}
	if mapStr(row, "Name") != "" && s.embyDBOk() {
		if db, err := s.embyDB(); err == nil {
			if rows, err := queryMaps(db, "select Id,Path,Width,Height,Size from MediaItems where type=5 and Name=? and Id<>?",
				mapStr(row, "Name"), mapStr(row, "Id")); err == nil {
				for _, r := range rows {
					hp := s.mediaHostFile(mapStr(r, "Path"))
					if hp == "" {
						continue
					}
					lab := verLabel(hp, numInt(r["Width"]), numInt(r["Height"]))
					parent := pyBasename(pyDirname(hp))
					if parent != "" && lab == "默认" {
						lab = "默认 · " + parent
					}
					add(mapStr(r, "Id"), hp, numInt(r["Width"]), numInt(r["Height"]), numInt64(r["Size"]), lab)
				}
			}
		}
	}
	curFn := pyBasename(primaryHP)
	for i := range out {
		out[i].Current = out[i].ID == iid && out[i].File == curFn
	}
	s.verMu.Lock()
	s.verSeq++
	s.verMap[iid] = &verCacheEntry{at: time.Now(), seq: s.verSeq, versions: out}
	if len(s.verMap) > 2000 {
		type kv struct {
			k string
			s int64
		}
		all := make([]kv, 0, len(s.verMap))
		for k, e := range s.verMap {
			all = append(all, kv{k, e.seq})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].s < all[j].s })
		for i := 0; i < len(all) && i < 500; i++ {
			delete(s.verMap, all[i].k)
		}
	}
	s.verMu.Unlock()
	return append([]Version(nil), out...)
}

func (s *Server) embyDetail(iid string) map[string]any {
	if !s.embyDBOk() {
		return map[string]any{"error": "未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB"}
	}
	row := s.itemRow(iid)
	if row == nil {
		return map[string]any{"error": "not found"}
	}
	p := mapStr(row, "Path")
	hp := s.mediaHostFile(p)
	folder := pyDirname(hp)
	nfo := map[string]any{}
	if folder != "" {
		nfo = nfoFull(folder)
	}
	imgs := s.imagesLocal(row)
	plot := strings.TrimSpace(mapStr(row, "Overview"))
	if plot == "" {
		plot = orEmpty(nfo["plot"])
	}
	if plot == "" {
		plot = orEmpty(nfo["outline"])
	}
	plot = cleanPlot(plot)
	var year any = row["ProductionYear"]
	if !pyTruthy(year) {
		if ny := orEmpty(nfo["year"]); ny != "" && isDigits(ny) {
			year = ny
		} else {
			year = ""
		}
	}
	premiere := orEmpty(nfo["premiered"])
	if pd := row["PremiereDate"]; pd != nil {
		switch t := pd.(type) {
		case int64:
			if t != 0 {
				premiere = time.Unix(t, 0).Format("2006-01-02")
			}
		case float64:
			if t != 0 {
				premiere = time.Unix(int64(t), 0).Format("2006-01-02")
			}
		}
	}
	backdrop := ""
	if imgs["Backdrop"] != "" || findArt(folder, []string{"fanart", "backdrop", "thumb"}) != "" {
		backdrop = "/api/emby/image?id=" + iid + "&kind=backdrop"
	}
	name := mapStr(row, "Name")
	if name == "" {
		name = orEmpty(nfo["title"])
	}
	tags, genres, actors := nfoList(nfo, "tags"), nfoList(nfo, "genres"), nfoList(nfo, "actors")
	return map[string]any{
		"id": iid, "name": name, "lib": s.embyLibName(p), "plot": plot,
		"year": year, "premiere": premiere, "studio": orEmpty(nfo["studio"]),
		"runtime": orEmpty(nfo["runtime"]), "num": orEmpty(nfo["num"]),
		"tags": tags, "genres": genres, "actors": actors,
		"path": hp, "folder": folder,
		"poster": "/api/emby/poster?id=" + iid, "backdrop": backdrop,
		"has_nfo": len(nfo) > 0, "width": numInt(row["Width"]), "height": numInt(row["Height"]),
		"size": numInt64(row["Size"]), "versions": s.itemVersions(iid, row),
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// embyPlay mirrors emby_play(iid, ver): returns a browser-playable URL plus metadata.
func (s *Server) embyPlay(iid, ver string) (map[string]any, error) {
	if !s.embyDBOk() {
		return nil, errStr("未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB")
	}
	row := s.itemRow(iid)
	if row == nil {
		return nil, errStr("item not found")
	}
	baseHost := s.mediaHostFile(mapStr(row, "Path"))
	hostFile := baseHost
	if ver != "" {
		cand := filepath.Join(pyDirname(baseHost), pyBasename(ver))
		if fileExists(cand) {
			hostFile = cand
		}
	}
	if bad, reason := s.strmBadSource(hostFile); bad {
		return nil, errStr("源文件损坏或不可读：" + reason)
	}
	src := s.srcForHostfile(hostFile)
	if src == "" {
		return nil, errStr("没有可播放的源: " + mapStr(row, "Path"))
	}
	up := s.embyUp()
	codec, acodec, msid, session := "", "", "", ""
	width := numInt(row["Width"])
	height := numInt(row["Height"])
	dur := numInt64(row["RunTimeTicks"])
	container := strings.TrimSpace(mapStr(row, "Container"))
	if container == "" {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(hostFile)), ".")
		if ext == "strm" {
			ext = ""
		}
		container = ext
	}
	var embyPos int64
	if up {
		func() {
			defer func() { recover() }()
			uid := s.embyUserID()
			body := map[string]any{"DeviceProfile": map[string]any{
				"MaxStreamingBitrate": 120000000,
				"DirectPlayProfiles": []any{map[string]any{"Container": "mp4,m4v,ts,mkv,webm", "Type": "Video",
					"VideoCodec": "h264,hevc,vp9,av1", "AudioCodec": "aac,mp3,opus,flac"}},
				"TranscodingProfiles": []any{map[string]any{"Container": "ts", "Type": "Video", "VideoCodec": "h264",
					"AudioCodec": "aac", "Protocol": "hls"}},
			}}
			_, d, err := s.embyJSON("POST", "/Items/"+iid+"/PlaybackInfo", url.Values{"UserId": {uid}}, body, 6*time.Second)
			if err != nil {
				return
			}
			dm, _ := d.(map[string]any)
			ms := map[string]any{}
			if arr, ok := dm["MediaSources"].([]any); ok && len(arr) > 0 {
				ms, _ = arr[0].(map[string]any)
			}
			if ms == nil {
				ms = map[string]any{}
			}
			streams, _ := ms["MediaStreams"].([]any)
			v, a := map[string]any{}, map[string]any{}
			for _, st := range streams {
				sm, _ := st.(map[string]any)
				if sm == nil {
					continue
				}
				if sm["Type"] == "Video" && len(v) == 0 {
					v = sm
				}
				if sm["Type"] == "Audio" && len(a) == 0 {
					a = sm
				}
			}
			codec = orEmpty(v["Codec"])
			acodec = orEmpty(a["Codec"])
			if width == 0 {
				width = numInt(v["Width"])
			}
			if height == 0 {
				height = numInt(v["Height"])
			}
			if container == "" {
				container = orEmpty(ms["Container"])
			}
			msid = orEmpty(ms["Id"])
			session = orEmpty(dm["PlaySessionId"])
			if dur == 0 {
				dur = numInt64(ms["RunTimeTicks"])
			}
			if _, item, err := s.embyJSON("GET", "/Users/"+uid+"/Items/"+iid, nil, nil, 6*time.Second); err == nil {
				if im, ok := item.(map[string]any); ok {
					if ud, ok := im["UserData"].(map[string]any); ok {
						embyPos = numInt64(ud["PlaybackPositionTicks"])
					}
				}
			}
		}()
	}
	pos := s.prog.get(iid, ver)
	if pos == 0 {
		pos = embyPos
	}
	versions := s.itemVersions(iid, row)
	name := mapStr(row, "Name")
	return map[string]any{
		"ok": true, "id": iid, "name": name, "lib": s.embyLibName(mapStr(row, "Path")),
		"src": src, "codec": codec, "acodec": acodec, "width": width, "height": height,
		"container": container, "session": session, "msid": msid,
		"duration_ticks": dur, "position_ticks": pos, "file": pyBasename(hostFile),
		"versions": versions, "offline": !up,
	}, nil
}

// embyPlaylist mirrors emby_playlist(iid, limit=60): same series prefix in the same library.
func (s *Server) embyPlaylist(iid string) map[string]any {
	if !s.embyDBOk() {
		return map[string]any{"items": []any{}, "index": 0, "sid": ""}
	}
	db, err := s.embyDB()
	if err != nil {
		return map[string]any{"items": []any{}, "index": 0, "sid": ""}
	}
	rows, err := queryMaps(db, "select Name, Path from MediaItems where Id = ?", iid)
	if err != nil || len(rows) == 0 {
		return map[string]any{"items": []any{}, "index": 0, "sid": s.embyServerID()}
	}
	name := mapStr(rows[0], "Name")
	path := mapStr(rows[0], "Path")
	m := playlistPrefixRe.FindStringSubmatch(name)
	libs := s.embyPageLibraries()
	var lib *Library
	for i := range libs {
		if strings.HasPrefix(path, strings.TrimRight(libs[i].Path, "/")+"/") {
			lib = &libs[i]
			break
		}
	}
	if m != nil && lib != nil {
		pre := m[1] + "-"
		pathPat := strings.TrimRight(lib.Path, "/") + "/%"
		cntRows, cerr := queryMaps(db, "select count(*) as n from MediaItems where type=5 and Path like ? and Name like ?", pathPat, pre+"%")
		total := 0
		if cerr == nil && len(cntRows) > 0 {
			total = int(mapInt64Must(cntRows[0], "n"))
		}
		posRows, perr := queryMaps(db, "select count(*) as n from MediaItems where type=5 and Path like ? and Name like ? and (Name < ? or (Name = ? and Id < ?))",
			pathPat, pre+"%", name, name, iid)
		pos := -1
		if perr == nil && len(posRows) > 0 {
			pos = int(mapInt64Must(posRows[0], "n"))
		}
		if total > 0 && pos >= 0 && pos < total {
			start := pos - 60/3
			if start < 0 {
				start = 0
			}
			if start+60 > total {
				start = total - 60
				if start < 0 {
					start = 0
				}
			}
			rows, err := queryMaps(db, "select Id, Name from MediaItems where type=5 and Path like ? and Name like ? order by Name, Id limit 60 offset ?",
				pathPat, pre+"%", start)
			if err == nil && len(rows) > 0 {
				items := make([]map[string]any, 0, len(rows))
				for _, x := range rows {
					items = append(items, map[string]any{"id": mapStr(x, "Id"), "name": mapStr(x, "Name")})
				}
				idx := pos - start
				if idx < 0 || idx >= len(items) || items[idx]["id"] != iid {
					idx = -1
					for i, x := range items {
						if x["id"] == iid {
							idx = i
							break
						}
					}
				}
				if idx >= 0 {
					return map[string]any{"items": items, "index": idx, "sid": s.embyServerID()}
				}
			}
		}
	}
	return map[string]any{"items": []any{map[string]any{"id": iid, "name": name}}, "index": 0, "sid": s.embyServerID()}
}

// ---- Emby overview / items ----

func (s *Server) embyLibCounts(lib Library) (map[string]any, error) {
	pat := strings.TrimRight(lib.Path, "/") + "/%"
	db, err := s.embyDB()
	if err != nil {
		return nil, err
	}
	var total, noPoster, noOverview sql.NullInt64
	err = db.QueryRow("select count(*), "+
		"sum(case when Images is null or Images='' or Images not like '%Primary%' then 1 else 0 end), "+
		"sum(case when Overview is null or Overview='' then 1 else 0 end) "+
		"from MediaItems where type=5 and Path like ?", pat).Scan(&total, &noPoster, &noOverview)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": lib.Name, "total": total.Int64, "no_poster": noPoster.Int64, "no_overview": noOverview.Int64}, nil
}

func (s *Server) embyOverview(force bool) map[string]any {
	if c := s.ensureCatalog(); c.usableNow() {
		return c.overview()
	}
	s.embyOVMu.Lock()
	if !force && s.embyOVSet && time.Since(s.embyOVAt) < 120*time.Second {
		v := s.embyOVV.data
		s.embyOVMu.Unlock()
		return v
	}
	s.embyOVMu.Unlock()
	elibs := []Library{}
	if s.embyDBOk() {
		elibs = s.embyPageLibraries()
	}
	libs := []map[string]any{}
	var total, np, no int64
	if len(elibs) > 0 {
		res := make([]map[string]any, len(elibs))
		errs := make([]error, len(elibs))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for i, l := range elibs {
			wg.Add(1)
			go func(i int, l Library) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				res[i], errs[i] = s.embyLibCounts(l)
			}(i, l)
		}
		wg.Wait()
		failed := false
		for _, e := range errs {
			if e != nil {
				failed = true
				break
			}
		}
		if failed {
			res = nil
			for _, l := range elibs {
				if x, err := s.embyLibCounts(l); err == nil {
					res = append(res, x)
				}
			}
		}
		for _, x := range res {
			if x == nil {
				continue
			}
			if numInt64(x["total"]) <= 0 {
				continue
			}
			libs = append(libs, x)
			total += numInt64(x["total"])
			np += numInt64(x["no_poster"])
			no += numInt64(x["no_overview"])
		}
	}
	out := map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libs, "ts": unixFloat(time.Now())}
	s.embyOVMu.Lock()
	s.embyOVV = &embyOverviewCache{data: out}
	s.embyOVAt = time.Now()
	s.embyOVSet = true
	s.embyOVMu.Unlock()
	return out
}

// embyItems mirrors _emby_items(q): paged listing of Emby library items with 120s cache.
func (s *Server) embyItems(q url.Values, allowed map[string]bool) (int, any) {
	lib := strings.TrimSpace(q.Get("lib"))
	f := q.Get("filter")
	if f == "" {
		f = "any"
	}
	if _, ok := embyFilters[f]; !ok {
		f = "any"
	}
	term := strings.TrimSpace(q.Get("q"))
	page := parseClampedInt(q.Get("page"), 1, 1, 100000)
	size := parseClampedInt(q.Get("size"), 24, 1, 60)
	if c := s.ensureCatalog(); c.usableNow() {
		return 200, c.items(lib, f, term, page, size, allowed)
	}
	ck := fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", lib, f, term, page, size)
	now := time.Now()
	s.itemsMu.Lock()
	if hit, ok := s.items[ck]; ok && now.Sub(hit.t) < 120*time.Second {
		payload := hit.payload
		s.itemsMu.Unlock()
		return 200, rawJSON(payload)
	}
	s.itemsMu.Unlock()
	if !s.embyDBOk() {
		return 200, map[string]any{"total": 0, "page": page, "size": size, "items": []any{}, "sid": "",
			"error": "未配置 Emby 数据库（library.db）"}
	}
	elibs := s.embyPageLibraries()
	lw, lwa := s.embyLibsWhere(elibs)
	where := []string{"type=5", lw, embyFilters[f]}
	args := append([]any{}, lwa...)
	if lib != "" {
		var hitLib *Library
		for i := range elibs {
			if elibs[i].Name == lib {
				hitLib = &elibs[i]
				break
			}
		}
		if hitLib == nil {
			return 400, map[string]any{"error": "bad lib"}
		}
		where = append(where, "Path like ?")
		args = append(args, strings.TrimRight(hitLib.Path, "/")+"/%")
	}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(Name like ? or Path like ?)")
		args = append(args, like, like)
	}
	w := strings.Join(where, " and ")
	db, err := s.embyDB()
	if err != nil {
		return 500, map[string]any{"error": err.Error()}
	}
	var total int64
	db.QueryRow("select count(*) from MediaItems where "+w, args...).Scan(&total)
	rows, err := queryMaps(db, "select Id, Name, Path, Images, Overview, ProductionYear, PremiereDate from MediaItems where "+w+
		" order by Name limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		return 500, map[string]any{"error": err.Error()}
	}
	mp := map[string][]any{}
	if s.mdcEnabled() {
		mp = s.mdcDirMap()
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		path := mapStr(r, "Path")
		folder := pyDirname(s.embyHost(path))
		hasNfo, hasPosterFile := false, false
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				low := strings.ToLower(e.Name())
				if strings.HasSuffix(low, ".nfo") {
					hasNfo = true
				}
				if strings.Contains(low, "poster") {
					hasPosterFile = true
				}
			}
		}
		var mdcID any
		mdcNumber := ""
		if m := mp[filepath.Clean(folder)]; m != nil {
			mdcID = m[0]
			mdcNumber = pyStr(m[1])
		}
		img := mapStr(r, "Images")
		overview := mapStr(r, "Overview")
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": mapStr(r, "Name"), "path": path, "folder": folder,
			"lib":          s.libOfPath(path, elibs),
			"has_poster":   strings.Contains(img, "Primary"),
			"has_overview": strings.TrimSpace(overview) != "",
			"has_nfo":      hasNfo, "has_poster_file": hasPosterFile,
			"mdc_id": mdcID, "mdc_number": mdcNumber,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
	}
	payload := jsonBytes(map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": s.embyServerID()})
	s.itemsMu.Lock()
	s.items[ck] = &itemsCacheEntry{t: time.Now(), payload: payload}
	if len(s.items) > 300 {
		type kv struct {
			k string
			t time.Time
		}
		all := make([]kv, 0, len(s.items))
		for k, e := range s.items {
			all = append(all, kv{k, e.t})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
		for i := 0; i < len(all) && i < 100; i++ {
			delete(s.items, all[i].k)
		}
	}
	s.itemsMu.Unlock()
	return 200, rawJSON(payload)
}

// rawJSON marks a pre-serialized JSON payload so handlers can write it verbatim.
type rawJSON []byte

// ---- mdc_dir_map / mdc task ----

func (s *Server) mdcDirMap() map[string][]any {
	s.mdcDirsMu.Lock()
	defer s.mdcDirsMu.Unlock()
	if s.mdcDirsSet && time.Since(s.mdcDirsAt) < 120*time.Second {
		return s.mdcDirsV
	}
	mp := map[string][]any{}
	const P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	if db, err := s.mdcDB(); err == nil {
		if rows, err := queryMaps(db, "select id, target_path, number from task where status=2 and target_path like ?", P+"%"); err == nil {
			for _, r := range rows {
				d := strings.Replace(slashDir(mapStr(r, "target_path")), P, s.cfg.EmbyMediaHost+"R+18/JAV/", 1)
				id, _ := mapInt64(r, "id")
				mp[filepath.Clean(d)] = []any{id, mapStr(r, "number")}
			}
		}
	}
	s.mdcDirsV, s.mdcDirsAt, s.mdcDirsSet = mp, time.Now(), true
	return mp
}

func (s *Server) invalidateMdcDirs() {
	s.mdcDirsMu.Lock()
	s.mdcDirsAt = time.Time{}
	s.mdcDirsMu.Unlock()
}

func (s *Server) mdcTask(tid string) (any, error) {
	status, _, b, err := s.fetch("GET", strings.TrimRight(s.cfg.MdcAPI, "/")+"/api/tasks/"+tid, nil, nil, 15*time.Second, s.apiClient)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, &statusError{Code: status, Body: b}
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// ---- Emby posters/images ----

// embyPosterBytes returns poster bytes and, when served from a local file, its path
// (local files are streamed with Cache-Control max-age=3600 like the Python _file()).
func (s *Server) embyPosterBytes(iid string) ([]byte, string) {
	if row := s.itemRow(iid); row != nil {
		if hp := s.imagesLocal(row)["Primary"]; hp != "" && fileExists(hp) {
			if b, err := os.ReadFile(hp); err == nil {
				return b, hp
			}
		}
		folder := pyDirname(s.mediaHostFile(mapStr(row, "Path")))
		if folder != "" && dirExists(folder) {
			if ents, err := os.ReadDir(folder); err == nil {
				names := make([]string, 0, len(ents))
				for _, e := range ents {
					names = append(names, e.Name())
				}
				if p := findPoster(folder, names); p != "" && fileExists(p) {
					if b, err := os.ReadFile(p); err == nil {
						return b, p
					}
				}
			}
		}
	}
	if _, b, err := s.embyAPI("GET", "/Items/"+iid+"/Images/Primary",
		url.Values{"maxHeight": {"420"}, "quality": {"90"}}, nil, 10*time.Second); err == nil && len(b) > 0 {
		return b, ""
	}
	return nil, ""
}

// embyImageBytes returns backdrop/poster bytes (and the local path when local), falling back to the Emby API.
func (s *Server) embyImageBytes(iid, kind string) ([]byte, string) {
	if row := s.itemRow(iid); row != nil {
		imgs := s.imagesLocal(row)
		hp := imgs["Backdrop"]
		keys := []string{"fanart", "backdrop", "thumb"}
		if kind == "poster" {
			hp = imgs["Primary"]
			keys = []string{"poster", "folder", "cover"}
		}
		if hp == "" {
			folder := pyDirname(s.mediaHostFile(mapStr(row, "Path")))
			hp = findArt(folder, keys)
		}
		if hp != "" && fileExists(hp) {
			if b, err := os.ReadFile(hp); err == nil {
				return b, hp
			}
		}
	}
	kindName := "Backdrop"
	if kind == "poster" {
		kindName = "Primary"
	}
	if _, b, err := s.embyAPI("GET", "/Items/"+iid+"/Images/"+kindName,
		url.Values{"maxHeight": {"720"}, "quality": {"85"}}, nil, 10*time.Second); err == nil && len(b) > 0 {
		return b, ""
	}
	return nil, ""
}

// ---- Emby actions ----

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (s *Server) embyAction(act, iid string) (int, map[string]any) {
	switch act {
	case "refresh":
		code, _, err := s.embyAPI("POST", "/Items/"+iid+"/Refresh",
			url.Values{
				"MetadataRefreshMode": {"FullRefresh"},
				"ImageRefreshMode":    {"FullRefresh"},
				"ReplaceAllMetadata":  {"false"},
				"ReplaceAllImages":    {"false"},
				"Recursive":           {"false"},
			}, nil, 60*time.Second)
		if err != nil {
			if se, ok := err.(*statusError); ok {
				return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
			}
			return 500, map[string]any{"error": err.Error()}
		}
		return 200, map[string]any{"ok": true, "code": code}

	case "nfo_push":
		db, err := s.embyDB()
		if err != nil {
			return 500, map[string]any{"error": err.Error()}
		}
		rows, err := queryMaps(db, "select Path from MediaItems where Id = ?", iid)
		if err != nil || len(rows) == 0 || mapStr(rows[0], "Path") == "" {
			return 404, map[string]any{"error": "item not found"}
		}
		rawPath := mapStr(rows[0], "Path")
		folder := pyDirname(s.embyHost(rawPath))
		stem := strings.TrimSuffix(pyBasename(rawPath), filepath.Ext(pyBasename(rawPath)))
		nfo := parseNfoFolder(folder, stem)
		if nfo == nil {
			return 400, map[string]any{"error": "目录里没有 NFO 文件"}
		}
		plot := orEmpty(nfo["plot"])
		genres, _ := nfo["genres"].([]string)
		premiered := orEmpty(nfo["premiered"])
		yearVal := nfo["year"]
		changed := []string{}
		if plot != "" || len(genres) > 0 || premiered != "" || pyTruthy(yearVal) {
			_, users, err := s.embyJSON("GET", "/Users", nil, nil, 60*time.Second)
			if err != nil {
				if se, ok := err.(*statusError); ok {
					return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
				}
				return 500, map[string]any{"error": err.Error()}
			}
			uid := ""
			if arr, ok := users.([]any); ok && len(arr) > 0 {
				if m, ok := arr[0].(map[string]any); ok {
					uid = orEmpty(m["Id"])
				}
			}
			if uid == "" {
				return 502, map[string]any{"error": "拿不到 Emby 用户"}
			}
			_, dtoAny, err := s.embyJSON("GET", "/Users/"+uid+"/Items/"+iid, nil, nil, 60*time.Second)
			if err != nil {
				if se, ok := err.(*statusError); ok {
					return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
				}
				return 500, map[string]any{"error": err.Error()}
			}
			dto, ok := dtoAny.(map[string]any)
			if !ok {
				return 500, map[string]any{"error": "Emby 返回格式异常"}
			}
			if plot != "" {
				dto["Overview"] = plot
				changed = append(changed, "Overview")
			}
			if len(genres) > 0 {
				dto["Genres"] = genres
				gi := make([]map[string]any, 0, len(genres))
				for _, g := range genres {
					gi = append(gi, map[string]any{"Name": g})
				}
				dto["GenreItems"] = gi
				changed = append(changed, "Genres")
			}
			if premiered != "" {
				dto["PremiereDate"] = premiered + "T00:00:00.0000000Z"
				changed = append(changed, "PremiereDate")
			}
			if pyTruthy(yearVal) {
				dto["ProductionYear"] = numInt(yearVal)
				changed = append(changed, "ProductionYear")
			}
			if _, _, err := s.embyAPI("POST", "/Items/"+iid, nil, dto, 60*time.Second); err != nil {
				if se, ok := err.(*statusError); ok {
					return 502, map[string]any{"error": fmt.Sprintf("Emby 返回 %d", se.Code), "body": truncateRunes(string(se.Body), 300)}
				}
				return 500, map[string]any{"error": err.Error()}
			}
		}
		return 200, map[string]any{"ok": true, "changed": changed, "nfo": nfo["file"], "empty_plot": plot == ""}

	case "mdc_restart":
		if !s.mdcEnabled() {
			return 400, map[string]any{"error": "MDCNG 未启用"}
		}
		db, err := s.embyDB()
		if err != nil {
			return 500, map[string]any{"error": err.Error()}
		}
		rows, err := queryMaps(db, "select Path from MediaItems where Id = ?", iid)
		if err != nil || len(rows) == 0 || mapStr(rows[0], "Path") == "" {
			return 404, map[string]any{"error": "item not found"}
		}
		folder := pyDirname(s.embyHost(mapStr(rows[0], "Path")))
		m := s.mdcDirMap()[filepath.Clean(folder)]
		if m == nil {
			return 404, map[string]any{"error": "没有匹配到 MDC 任务"}
		}
		tid := numInt64(m[0])
		if mdb, err := s.mdcDB(); err == nil {
			if r2, err := queryMaps(mdb, "select source_path from task where id = ?", tid); err == nil && len(r2) > 0 {
				src := s.hostPath(mapStr(r2[0], "source_path"))
				if src == "" || !pathExists(src) {
					return 409, map[string]any{"error": "源文件已不在 MDCNG 监控目录，MDC 重刮会失败；请改用 Emby 刷新或 NFO 回写"}
				}
			}
		}
		code, text := s.mdcRequest(fmt.Sprintf("/api/tasks/%d/restart", tid), map[string]any{}, "POST")
		s.invalidateStats()
		status := 200
		if code >= 400 {
			status = code
		}
		return status, map[string]any{"ok": code < 400, "mdc_id": tid, "code": code, "body": truncateRunes(text, 300)}
	}
	return 400, map[string]any{"error": "unknown action"}
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ---- Emby progress reporting ----

func (s *Server) embyProgress(req map[string]any) map[string]any {
	iid := orEmpty(req["id"])
	ticks := numInt64(req["ticks"])
	ver := orEmpty(req["ver"])
	stopped := pyTruthy(req["stopped"])
	saveTicks := ticks
	if stopped {
		saveTicks = 0
	}
	s.prog.set(iid, ver, saveTicks)
	if !s.embyUp() {
		return map[string]any{"ok": true, "local": true, "emby": false}
	}
	body := map[string]any{
		"ItemId": iid, "MediaSourceId": orEmpty(req["msid"]), "PlaySessionId": orEmpty(req["session"]),
		"PositionTicks": ticks, "CanSeek": true, "IsPaused": pyTruthy(req["paused"]), "IsMuted": false,
	}
	path := "/Sessions/Playing/Progress"
	if stopped {
		body["EventName"] = "Stop"
		path = "/Sessions/Playing/Stopped"
	} else {
		body["EventName"] = "TimeUpdate"
	}
	tok := s.embyUserToken()
	data := jsonBytes(body)
	status, _, _, err := s.fetch("POST", strings.TrimRight(s.cfg.EmbyURL, "/")+path, data,
		map[string]string{"X-Emby-Token": tok, "Content-Type": "application/json"}, 6*time.Second, s.apiClient)
	if err != nil {
		return map[string]any{"ok": true, "local": true, "error": err.Error()}
	}
	return map[string]any{"ok": true, "local": true, "code": status}
}

// ---- home rails ----

// homeLibLatest mirrors home_lib_latest(libname, limit).
func (s *Server) homeLibLatest(libname string, limit int) map[string]any {
	if limit == 0 {
		limit = 18
	}
	limit = clampInt(limit, 4, 30)
	libs := s.getLibraries()
	var lib *Library
	for i := range libs {
		if libs[i].Name == libname {
			lib = &libs[i]
			break
		}
	}
	if lib == nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": unixFloat(time.Now()), "sid": ""}
	}
	if lib.Source != "emby" {
		return s.scanFolderLibrary(*lib, limit)
	}
	s.homeLibMu.Lock()
	hit := s.homeLib[libname]
	s.homeLibMu.Unlock()
	if hit != nil && time.Since(hit.t) < 60*time.Second {
		items := hit.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "lib": libname, "ts": unixFloat(hit.t), "sid": s.embyServerID()}
	}
	pat := strings.TrimRight(lib.Path, "/") + "/%"
	db, err := s.embyDB()
	if err != nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": unixFloat(time.Now()), "sid": "", "error": err.Error()}
	}
	rows, err := queryMaps(db, "select Id, Name, Path, DateCreated from MediaItems where type=5 and Path like ?"+
		" and Images like '%Primary%' order by DateCreated desc limit 120", pat)
	if err != nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": unixFloat(time.Now()), "sid": "", "error": err.Error()}
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "Name")
		if seen[nm] {
			continue
		}
		seen[nm] = true
		ts, _ := mapInt64(r, "DateCreated")
		date := ""
		if ts != 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": nm, "lib": libname, "date": date,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
		if len(items) >= 24 {
			break
		}
	}
	now := time.Now()
	s.homeLibMu.Lock()
	s.homeLib[libname] = &homeLibCache{t: now, items: items}
	s.homeLibMu.Unlock()
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "lib": libname, "ts": unixFloat(now), "sid": s.embyServerID()}
}

// homeLatest mirrors home_latest(limit): recently added Emby movies with posters, deduped by name.
func (s *Server) homeLatest(limit int) map[string]any {
	if limit == 0 {
		limit = 24
	}
	limit = clampInt(limit, 4, 40)
	s.homeLatestMu.Lock()
	v := s.homeLatestV
	s.homeLatestMu.Unlock()
	if v != nil && time.Since(v.at) < 60*time.Second {
		items := v.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "ts": v.ts, "sid": v.sid}
	}
	if !s.embyDBOk() {
		return map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""}
	}
	elibs := s.embyPageLibraries()
	lw, lwa := s.embyLibsWhere(elibs)
	db, err := s.embyDB()
	if err != nil {
		return map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""}
	}
	rows, err := queryMaps(db, "select Id, Name, Path, DateCreated from MediaItems where type=5 and "+lw+
		" and Images like '%Primary%' order by DateCreated desc limit 400", lwa...)
	if err != nil {
		return map[string]any{"items": []any{}, "ts": unixFloat(time.Now()), "sid": ""}
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "Name")
		if seen[nm] {
			continue
		}
		seen[nm] = true
		ts, _ := mapInt64(r, "DateCreated")
		date := ""
		if ts != 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": nm,
			"lib":    s.libOfPath(mapStr(r, "Path"), elibs),
			"date":   date,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
		if len(items) >= 40 {
			break
		}
	}
	now := time.Now()
	sid := s.embyServerID()
	full := &homeLatestCache{at: now, ts: unixFloat(now), sid: sid, items: items}
	s.homeLatestMu.Lock()
	s.homeLatestV = full
	s.homeLatestMu.Unlock()
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "ts": full.ts, "sid": sid}
}

// homeMdcLatest mirrors home_mdc_latest(limit): recently scraped MDC tasks with existing posters.
func (s *Server) homeMdcLatest(limit int) map[string]any {
	if limit == 0 {
		limit = 18
	}
	limit = clampInt(limit, 4, 30)
	s.homeMdcMu.Lock()
	v := s.homeMdcV
	s.homeMdcMu.Unlock()
	if v != nil && time.Since(v.at) < 60*time.Second {
		items := v.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "ts": v.ts}
	}
	const P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	items := []map[string]any{}
	db, err := s.mdcDB()
	if err == nil {
		if rows, err := queryMaps(db, "select id, number, title, image_result, target_path, created_at from task "+
			"where status=2 and image_result is not null and image_result != '' order by id desc limit 300"); err == nil {
			for _, r := range rows {
				p := orEmpty(jsonObj(mapStr(r, "image_result"))["poster"])
				if p == "" {
					continue
				}
				hp := s.hostPath(p)
				if hp == "" || !fileExists(hp) {
					continue
				}
				lib := ""
				tp := mapStr(r, "target_path")
				if strings.HasPrefix(tp, P) && len(tp) > len(P) {
					runes := []rune(tp[len(P):])
					if len(runes) > 0 {
						lib = "小姐姐" + string(runes[0])
					}
				}
				created := mapStr(r, "created_at")
				tm := ""
				if len(created) >= 16 {
					tm = strings.ReplaceAll(created[5:16], "T", " ")
				}
				id, _ := mapInt64(r, "id")
				items = append(items, map[string]any{
					"id": id, "number": mapStr(r, "number"), "title": mapStr(r, "title"), "lib": lib,
					"time": tm, "poster": "/img?p=" + pyQuote(p, "/"),
				})
				if len(items) >= 30 {
					break
				}
			}
		}
	}
	now := time.Now()
	full := &homeMdcCache{at: now, ts: unixFloat(now), items: items}
	s.homeMdcMu.Lock()
	s.homeMdcV = full
	s.homeMdcMu.Unlock()
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "ts": full.ts}
}

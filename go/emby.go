package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var videoExt = []string{".strm", ".mp4", ".mkv", ".avi", ".wmv", ".mov", ".ts", ".m2ts", ".flv", ".rmvb"}

func isVideo(name string) bool {
	l := strings.ToLower(name)
	for _, e := range videoExt {
		if strings.HasSuffix(l, e) {
			return true
		}
	}
	return false
}

func embyHost(p string) string {
	if strings.HasPrefix(p, EmbyMediaPrefix) {
		return EmbyMediaHost + p[len(EmbyMediaPrefix):]
	}
	return p
}

func mediaHostFile(p string) string {
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "/Media/") {
		return embyHost(p)
	}
	if hp, ok := hostPath(p); ok {
		return hp
	}
	return p
}

func readStrm(hp string) string {
	b, err := os.ReadFile(hp)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			return line
		}
	}
	return ""
}

func srcForHostFile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		u := readStrm(hp)
		if u != "" {
			return "/api/emby/media?u=" + url.QueryEscape(u)
		}
		return ""
	}
	return "/api/local/stream?p=" + url.QueryEscape(hp)
}

func allowedMediaFile(hp string) bool {
	rp, err := filepath.EvalSymlinks(hp)
	if err != nil {
		rp = hp
	}
	roots := []string{EmbyMediaHost}
	for _, l := range getLibraries() {
		if l.Source == "folder" || l.Source == "local" {
			if r := resolveHostPath(l.Path); r != "" {
				if rr, err := filepath.EvalSymlinks(r); err == nil {
					r = rr
				}
				roots = append(roots, r)
			}
		}
	}
	for _, r := range roots {
		r = strings.TrimRight(r, "/")
		if rp == r || strings.HasPrefix(rp, r+"/") {
			return true
		}
	}
	return false
}

var verStripRe = regexp.MustCompile(`\s*\([^)]*\)`)
var verLabelRe = regexp.MustCompile(`^[A-Za-z0-9]+-\d+[-_ ]+(.+)$`)

func verLabel(fn string, w, h int) string {
	base := strings.TrimSuffix(filepath.Base(fn), filepath.Ext(fn))
	base = strings.TrimSpace(verStripRe.ReplaceAllString(base, ""))
	if m := verLabelRe.FindStringSubmatch(base); len(m) > 1 {
		return strings.Trim(strings.TrimSpace(m[1]), " -_")
	}
	if h > 0 {
		if h >= 2000 {
			return "4K"
		}
		if h >= 1000 {
			return "1080p"
		}
		if h >= 700 {
			return "720p"
		}
	}
	return "默认"
}

var (
	verCacheMu sync.Mutex
	verCache   = map[string]verCacheEntry{}
)

type verCacheEntry struct {
	at    time.Time
	items []map[string]any
}

func itemRow(iid string) map[string]any {
	r, err := queryOne(EmbyDB, "select Id,Name,Path,Overview,ProductionYear,PremiereDate,RunTimeTicks,Images,Width,Height,Size,Container from MediaItems where Id=?", iid)
	if err != nil || r == nil {
		if lr := localItemRow(iid); lr != nil {
			return lr
		}
		return nil
	}
	return r
}

func itemVersions(iid string, row map[string]any) []map[string]any {
	verCacheMu.Lock()
	if e, ok := verCache[iid]; ok && time.Since(e.at) < 5*time.Minute {
		verCacheMu.Unlock()
		out := make([]map[string]any, len(e.items))
		for i, v := range e.items {
			c := map[string]any{}
			for k, x := range v {
				c[k] = x
			}
			out[i] = c
		}
		return out
	}
	verCacheMu.Unlock()
	if row == nil {
		row = itemRow(iid)
	}
	if row == nil {
		return []map[string]any{}
	}
	out := []map[string]any{}
	seen := map[string]bool{}
	primaryHP := mediaHostFile(str(row["Path"]))
	add := func(vid, hp string, w, h, size int64, labelHint string) {
		if hp == "" {
			return
		}
		rp, err := filepath.EvalSymlinks(hp)
		if err != nil {
			rp = hp
		}
		if seen[rp] || !fileExists(rp) {
			return
		}
		seen[rp] = true
		fn := filepath.Base(rp)
		lab := labelHint
		if lab == "" {
			lab = verLabel(fn, int(w), int(h))
		}
		if size == 0 && !strings.HasSuffix(strings.ToLower(fn), ".strm") {
			if st, err := os.Stat(rp); err == nil {
				size = st.Size()
			}
		}
		kind := "local"
		if strings.HasSuffix(strings.ToLower(fn), ".strm") {
			kind = "strm"
		}
		rec := map[string]any{"id": vid, "file": fn, "label": lab, "kind": kind, "size": size, "width": w, "height": h, "extZh": hasExternalSub(rp)}
		for i, ex := range out {
			if str(ex["label"]) == lab {
				if str(ex["kind"]) == "strm" && kind != "strm" {
					out[i] = rec
				}
				return
			}
		}
		out = append(out, rec)
	}
	folder := filepath.Dir(primaryHP)
	primaryFn := filepath.Base(primaryHP)
	if dirExists(folder) {
		if ents, err := os.ReadDir(folder); err == nil {
			names := []string{}
			for _, e := range ents {
				names = append(names, e.Name())
			}
			sort.Strings(names)
			for _, f := range names {
				if isVideo(f) {
					var sz int64
					if f == primaryFn {
						sz = intval(row["Size"])
					}
					add(str(row["Id"]), filepath.Join(folder, f), intval(row["Width"]), intval(row["Height"]), sz, "")
				}
			}
		}
	}
	if str(row["Name"]) != "" && embyDBOK() {
		if rows, err := queryMaps(EmbyDB, "select Id,Path,Width,Height,Size from MediaItems where type=5 and Name=? and Id<>?", str(row["Name"]), str(row["Id"])); err == nil {
			for _, r := range rows {
				hp := mediaHostFile(str(r["Path"]))
				if hp == "" {
					continue
				}
				lab := verLabel(hp, int(intval(r["Width"])), int(intval(r["Height"])))
				parent := filepath.Base(filepath.Dir(hp))
				if parent != "" && lab == "默认" {
					lab = "默认 · " + parent
				}
				add(str(r["Id"]), hp, intval(r["Width"]), intval(r["Height"]), intval(r["Size"]), lab)
			}
		}
	}
	curFn := filepath.Base(primaryHP)
	for _, v := range out {
		v["current"] = str(v["id"]) == iid && str(v["file"]) == curFn
	}
	verCacheMu.Lock()
	verCache[iid] = verCacheEntry{at: time.Now(), items: out}
	if len(verCache) > 2000 {
		n := 0
		for k := range verCache {
			delete(verCache, k)
			n++
			if n > 500 {
				break
			}
		}
	}
	verCacheMu.Unlock()
	res := make([]map[string]any, len(out))
	for i, v := range out {
		c := map[string]any{}
		for k, x := range v {
			c[k] = x
		}
		res[i] = c
	}
	return res
}

type nfoXML struct {
	Title         string   `xml:"title"`
	Plot          string   `xml:"plot"`
	Outline       string   `xml:"outline"`
	Studio        string   `xml:"studio"`
	Year          string   `xml:"year"`
	Premiered     string   `xml:"premiered"`
	ReleaseDate   string   `xml:"releasedate"`
	Runtime       string   `xml:"runtime"`
	Num           string   `xml:"num"`
	OriginalTitle string   `xml:"originaltitle"`
	Series        string   `xml:"series"`
	Label         string   `xml:"label"`
	Publisher     string   `xml:"publisher"`
	Tags          []string `xml:"tag"`
	Genres        []string `xml:"genre"`
	Actors        []struct {
		Name string `xml:"name"`
	} `xml:"actor"`
}

var brRe = regexp.MustCompile(`(?i)<br\s*/?>`)
var tagRe = regexp.MustCompile(`<[^>]+>`)

func cleanPlot(s string) string {
	s = brRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s))
}

func parseNfoFile(path string) (map[string]any, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var x nfoXML
	if err := xml.Unmarshal(b, &x); err != nil {
		return nil, false
	}
	tags := []string{}
	for _, t := range x.Tags {
		if t = strings.TrimSpace(t); t != "" {
			tags = append(tags, t)
		}
	}
	genres := []string{}
	for _, g := range x.Genres {
		if g = strings.TrimSpace(g); g != "" {
			genres = append(genres, g)
		}
	}
	actors := []string{}
	for _, a := range x.Actors {
		if a.Name = strings.TrimSpace(a.Name); a.Name != "" {
			actors = append(actors, a.Name)
		}
	}
	prem := strings.TrimSpace(x.Premiered)
	if prem == "" {
		prem = strings.TrimSpace(x.ReleaseDate)
	}
	return map[string]any{
		"title": strings.TrimSpace(x.Title), "plot": strings.TrimSpace(x.Plot), "outline": strings.TrimSpace(x.Outline),
		"studio": strings.TrimSpace(x.Studio), "year": strings.TrimSpace(x.Year), "premiered": prem,
		"runtime": strings.TrimSpace(x.Runtime), "num": strings.TrimSpace(x.Num),
		"original": strings.TrimSpace(x.OriginalTitle), "series": strings.TrimSpace(x.Series),
		"label": strings.TrimSpace(x.Label), "publisher": strings.TrimSpace(x.Publisher),
		"tags": tags, "genres": genres, "actors": actors, "file": filepath.Base(path),
	}, true
}

func nfoFull(folder string) map[string]any {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return map[string]any{}
	}
	for _, e := range ents {
		if strings.HasSuffix(strings.ToLower(e.Name()), ".nfo") {
			if m, ok := parseNfoFile(filepath.Join(folder, e.Name())); ok {
				return m
			}
			return map[string]any{}
		}
	}
	return map[string]any{}
}

func imagesLocal(row map[string]any) map[string]string {
	out := map[string]string{}
	for _, seg := range strings.Split(str(row["Images"]), "|") {
		parts := strings.Split(seg, "*")
		if len(parts) >= 3 {
			hp := mediaHostFile(parts[0])
			if hp != "" && fileExists(hp) {
				if _, ok := out[parts[2]]; !ok {
					out[parts[2]] = hp
				}
			}
		}
	}
	return out
}

func findArt(folder string, keys []string) string {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	names := []string{}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, f := range names {
		lf := strings.ToLower(f)
		if strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp") {
			for _, k := range keys {
				if strings.Contains(lf, k) {
					return filepath.Join(folder, f)
				}
			}
		}
	}
	return ""
}

func findPoster(dirpath string, files []string) string {
	lower := map[string]string{}
	for _, f := range files {
		lower[strings.ToLower(f)] = f
	}
	for _, cand := range []string{"poster.jpg", "poster.png", "poster.jpeg", "folder.jpg", "folder.png", "cover.jpg", "cover.png"} {
		if f, ok := lower[cand]; ok {
			return filepath.Join(dirpath, f)
		}
	}
	isImg := func(lf string) bool {
		return strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")
	}
	// 1) 明确带 poster 的图片优先，避免把横版 fanart 当成竖版封面
	for _, f := range files {
		lf := strings.ToLower(f)
		if isImg(lf) && strings.Contains(lf, "poster") {
			return filepath.Join(dirpath, f)
		}
	}
	// 2) cover/folder 类
	for _, f := range files {
		lf := strings.ToLower(f)
		if isImg(lf) && (strings.Contains(lf, "cover") || strings.Contains(lf, "folder")) {
			return filepath.Join(dirpath, f)
		}
	}
	// 3) 兜底才用 fanart/backdrop/thumb
	for _, f := range files {
		lf := strings.ToLower(f)
		if isImg(lf) && (strings.Contains(lf, "fanart") || strings.Contains(lf, "backdrop") || strings.Contains(lf, "thumb")) {
			return filepath.Join(dirpath, f)
		}
	}
	return ""
}

func embyDetail(iid string) map[string]any {
	if !embyDBOK() && !localItemExists(iid) {
		return map[string]any{"error": "未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB"}
	}
	row := itemRow(iid)
	if row == nil {
		return map[string]any{"error": "not found"}
	}
	p := str(row["Path"])
	hp := mediaHostFile(p)
	folder := filepath.Dir(hp)
	nfo := map[string]any{}
	if folder != "" {
		nfo = nfoFull(folder)
	}
	imgs := imagesLocal(row)
	plot := strings.TrimSpace(str(row["Overview"]))
	if plot == "" {
		plot = str(nfo["plot"])
	}
	if plot == "" {
		plot = str(nfo["outline"])
	}
	plot = cleanPlot(plot)
	var year any = row["ProductionYear"]
	if year == nil || str(year) == "" || str(year) == "0" {
		if y := str(nfo["year"]); y != "" && isDigits(y) {
			year = y
		} else {
			year = ""
		}
	}
	premiere := ""
	if pd := intval(row["PremiereDate"]); pd > 0 {
		premiere = time.Unix(pd, 0).Format("2006-01-02")
	} else {
		premiere = str(nfo["premiered"])
	}
	backdrop := ""
	if imgs["Backdrop"] != "" || findArt(folder, []string{"fanart", "backdrop", "thumb"}) != "" {
		backdrop = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop", iid)
	}
	lib := embyLibName(p)
	if lib == "" {
		lib = libOfPath(p, getLibraries())
	}
	return map[string]any{
		"id": iid, "name": firstNonEmpty(str(row["Name"]), str(nfo["title"])), "lib": lib, "plot": plot,
		"year": year, "premiere": premiere, "studio": str(nfo["studio"]),
		"runtime": str(nfo["runtime"]), "num": firstNonEmpty(str(nfo["num"]), numOf(str(row["Name"]))),
		"tags": nfoArr(nfo, "tags"), "genres": nfoArr(nfo, "genres"), "actors": nfoArr(nfo, "actors"),
		"path": hp, "folder": folder,
		"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", iid), "backdrop": backdrop,
		"has_nfo": len(nfo) > 0, "width": intval(row["Width"]), "height": intval(row["Height"]),
		"original": str(nfo["original"]), "series": str(nfo["series"]), "label": str(nfo["label"]), "publisher": str(nfo["publisher"]),
		"size": intval(row["Size"]), "versions": itemVersions(iid, row),
	}
}

func nfoArr(nfo map[string]any, key string) []string {
	if a, ok := nfo[key].([]string); ok {
		return a
	}
	return []string{}
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ---------------- Emby API ----------------

var (
	embyTokMu sync.Mutex
	embyTok   = struct {
		at time.Time
		v  string
	}{}
	embySidMu sync.Mutex
	embySid   = struct {
		at time.Time
		v  string
	}{}
	embyUpMu sync.Mutex
	embyUpC  = struct {
		at time.Time
		v  bool
	}{}
	embyUIDMu sync.Mutex
	embyUID   = struct {
		v string
	}{}
	embyUTokMu sync.Mutex
	embyUTok   = struct {
		at time.Time
		v  string
	}{}
)

func embyToken() string {
	embyTokMu.Lock()
	defer embyTokMu.Unlock()
	if embyTok.v != "" && time.Since(embyTok.at) < 10*time.Minute {
		return embyTok.v
	}
	tok := ""
	if r, err := queryOne(PSDB, "select value from settings where key='emby_api_key'"); err == nil && r != nil {
		tok = str(r["value"])
	}
	embyTok.v = tok
	embyTok.at = time.Now()
	return tok
}

func embyAPI(path, method string, params url.Values, body any, timeout time.Duration) (int, []byte, error) {
	u := EmbyURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Emby-Token", embyToken())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	cl := &http.Client{Timeout: timeout}
	resp, err := cl.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, b, errors.New(fmt.Sprintf("emby %d", resp.StatusCode))
	}
	return resp.StatusCode, b, nil
}

func embyAPIJSON(path, method string, params url.Values, body any, timeout time.Duration) (map[string]any, error) {
	_, b, err := embyAPI(path, method, params, body, timeout)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func embyIsUp() bool {
	embyUpMu.Lock()
	defer embyUpMu.Unlock()
	if time.Since(embyUpC.at) < 30*time.Second {
		return embyUpC.v
	}
	ok := false
	if _, _, err := embyAPI("/System/Info", "GET", nil, nil, 2*time.Second); err == nil {
		ok = true
	}
	embyUpC.at = time.Now()
	embyUpC.v = ok
	return ok
}

func embyServerID() string {
	if os.Getenv("MMA_NO_EMBY") == "1" {
		return ""
	}
	embySidMu.Lock()
	defer embySidMu.Unlock()
	if embySid.v != "" {
		return embySid.v
	}
	if time.Since(embySid.at) < 30*time.Second {
		return ""
	}
	if m, err := embyAPIJSON("/System/Info", "GET", nil, nil, 2*time.Second); err == nil {
		embySid.v = str(m["Id"])
	}
	embySid.at = time.Now()
	return embySid.v
}

func embyUserID() string {
	embyUIDMu.Lock()
	defer embyUIDMu.Unlock()
	if embyUID.v != "" {
		return embyUID.v
	}
	if _, b, err := embyAPI("/Users", "GET", nil, nil, 10*time.Second); err == nil {
		var arr []map[string]any
		if json.Unmarshal(b, &arr) == nil && len(arr) > 0 {
			embyUID.v = str(arr[0]["Id"])
		}
	}
	return embyUID.v
}

func embyUserToken() string {
	embyUTokMu.Lock()
	defer embyUTokMu.Unlock()
	if embyUTok.v != "" && time.Since(embyUTok.at) < time.Minute {
		return embyUTok.v
	}
	tok := ""
	if r, err := queryOne(AuthDB, "select AccessToken from Tokens_2 where UserId=1 and IsActive=1 order by DateLastActivityInt desc limit 1"); err == nil && r != nil {
		tok = str(r["AccessToken"])
	}
	if tok == "" {
		tok = embyToken()
	}
	embyUTok.v = tok
	embyUTok.at = time.Now()
	return tok
}

func embyPlay(iid, ver string) (map[string]any, error) {
	if !embyDBOK() && !localItemExists(iid) {
		return nil, errors.New("未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB")
	}
	row := itemRow(iid)
	if row == nil {
		return nil, errors.New("item not found")
	}
	baseHost := mediaHostFile(str(row["Path"]))
	hostFile := baseHost
	if ver != "" {
		v := filepath.FromSlash(ver)
		dir := filepath.Dir(baseHost)
		var cand string
		if filepath.IsAbs(v) {
			cand = filepath.Clean(v)
		} else {
			cand = filepath.Join(dir, v)
		}
		if strings.HasPrefix(cand, filepath.Clean(dir)+string(filepath.Separator)) && fileExists(cand) {
			hostFile = cand
		}
	}
	src := srcForHostFile(hostFile)
	if src == "" {
		return nil, errors.New("没有可播放的源: " + str(row["Path"]))
	}
	up := embyIsUp()
	codec, acodec, msid, session := "", "", "", ""
	width, height, dur := intval(row["Width"]), intval(row["Height"]), intval(row["RunTimeTicks"])
	container := strings.TrimSpace(str(row["Container"]))
	if container == "" {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(hostFile)), ".")
		if ext != "strm" {
			container = ext
		}
	}
	var embyPos int64
	if up {
		func() {
			defer func() { recover() }()
			uid := embyUserID()
			body := map[string]any{"DeviceProfile": map[string]any{
				"MaxStreamingBitrate": 120000000,
				"DirectPlayProfiles":  []map[string]any{{"Container": "mp4,m4v,ts,mkv,webm", "Type": "Video", "VideoCodec": "h264,hevc,vp9,av1", "AudioCodec": "aac,mp3,opus,flac"}},
				"TranscodingProfiles": []map[string]any{{"Container": "ts", "Type": "Video", "VideoCodec": "h264", "AudioCodec": "aac", "Protocol": "hls"}},
			}}
			d, err := embyAPIJSON(fmt.Sprintf("/Items/%s/PlaybackInfo?UserId=%s", iid, url.QueryEscape(uid)), "POST", nil, body, 1500*time.Millisecond)
			if err != nil {
				return
			}
			var ms map[string]any
			if arr, ok := d["MediaSources"].([]any); ok && len(arr) > 0 {
				ms, _ = arr[0].(map[string]any)
			}
			if ms == nil {
				ms = map[string]any{}
			}
			var v, a map[string]any
			if streams, ok := ms["MediaStreams"].([]any); ok {
				for _, x := range streams {
					m, _ := x.(map[string]any)
					if m == nil {
						continue
					}
					if str(m["Type"]) == "Video" && v == nil {
						v = m
					}
					if str(m["Type"]) == "Audio" && a == nil {
						a = m
					}
				}
			}
			if v != nil {
				codec = str(v["Codec"])
				if width == 0 {
					width = intval(v["Width"])
				}
				if height == 0 {
					height = intval(v["Height"])
				}
			}
			if a != nil {
				acodec = str(a["Codec"])
			}
			if container == "" {
				container = str(ms["Container"])
			}
			msid = str(ms["Id"])
			session = str(d["PlaySessionId"])
			if dur == 0 {
				dur = intval(ms["RunTimeTicks"])
			}
			if item, err := embyAPIJSON(fmt.Sprintf("/Users/%s/Items/%s", url.QueryEscape(uid), iid), "GET", nil, nil, 1500*time.Millisecond); err == nil {
				if ud, ok := item["UserData"].(map[string]any); ok {
					embyPos = intval(ud["PlaybackPositionTicks"])
				}
			}
		}()
	}
	pos := progGet(iid, ver)
	if pos == 0 {
		pos = embyPos
	}
	versions := itemVersions(iid, row)
	outSrc := src
	if strings.HasPrefix(src, "/api/emby/media") {
		outSrc = fmt.Sprintf("/api/stream?id=%s", url.QueryEscape(iid))
		if ver != "" {
			outSrc += "&ver=" + url.QueryEscape(ver)
		}
	}
	lib := embyLibName(str(row["Path"]))
	codecTag := ""
	if codec == "" {
		codec, acodec, codecTag = probeMediaCodec(hostFile)
	}
	return map[string]any{
		"ok": true, "id": iid, "name": str(row["Name"]), "lib": lib, "src": outSrc,
		"codec": codec, "acodec": acodec, "codec_tag": codecTag, "width": width, "height": height,
		"container": container, "session": session, "msid": msid,
		"duration_ticks": dur, "position_ticks": pos, "file": filepath.Base(hostFile),
		"versions": versions, "offline": !up,
		"subtitles": subtitleListForPlay(hostFile, iid, "", ""),
	}, nil
}

func handleEmbyPlay(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	ver := queryParam(r, "ver", "")
	if catalogUsableNow() {
		if d, err := catalogPlay(iid, ver); err == nil {
			sendJSON(w, 200, d)
			return
		}
	}
	d, err := embyPlay(iid, ver)
	if err != nil {
		sendErr(w, 404, err.Error())
		return
	}
	sendJSON(w, 200, d)
}

func handleEmbyDetail(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	if catalogUsableNow() {
		if cd := catalogDetail(iid); cd != nil {
			sendJSON(w, 200, cd)
			return
		}
	}
	d := embyDetail(iid)
	if _, ok := d["error"]; ok {
		sendJSON(w, 404, d)
		return
	}
	sendJSON(w, 200, d)
}

func handleEmbyPlaylist(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	if catalogUsableNow() {
		if pl := catalogPlaylist(iid, 60); pl != nil {
			sendJSON(w, 200, pl)
			return
		}
	}
	sendJSON(w, 200, embyPlaylist(iid, 60))
}

func embyPlaylist(iid string, limit int) map[string]any {
	if !embyDBOK() {
		return map[string]any{"items": []any{}, "index": 0, "sid": ""}
	}
	r, err := queryOne(EmbyDB, "select Name, Path from MediaItems where Id = ?", iid)
	if err != nil || r == nil {
		return map[string]any{"items": []any{}, "index": 0, "sid": embyServerID()}
	}
	name, path := str(r["Name"]), str(r["Path"])
	re := regexp.MustCompile(`^([A-Za-z0-9]+)-`)
	libs := embyPageLibraries()
	var lib *Library
	for i := range libs {
		if strings.HasPrefix(path, strings.TrimRight(libs[i].Path, "/")+"/") {
			lib = &libs[i]
			break
		}
	}
	if m := re.FindStringSubmatch(name); len(m) > 1 && lib != nil {
		pre := m[1] + "-"
		rows, err := queryMaps(EmbyDB, "select Id, Name from MediaItems where type=5 and Path like ? and Name like ? order by Name limit 300", strings.TrimRight(lib.Path, "/")+"/%", pre+"%")
		if err == nil && len(rows) > 1 {
			pos := -1
			for i, x := range rows {
				if str(x["Id"]) == iid {
					pos = i
					break
				}
			}
			start := 0
			if pos >= 0 {
				start = pos - limit/3
				if start < 0 {
					start = 0
				}
				if start+limit > len(rows) {
					start = len(rows) - limit
					if start < 0 {
						start = 0
					}
				}
			}
			items := []map[string]any{}
			idx := 0
			for i := start; i < len(rows) && len(items) < limit; i++ {
				it := map[string]any{"id": str(rows[i]["Id"]), "name": str(rows[i]["Name"])}
				if it["id"] == iid {
					idx = len(items)
				}
				items = append(items, it)
			}
			return map[string]any{"items": items, "index": idx, "sid": embyServerID()}
		}
	}
	return map[string]any{"items": []map[string]any{{"id": iid, "name": name}}, "index": 0, "sid": embyServerID()}
}

// ---------------- 首页列表 ----------------

func handleHomeLibLatest(w http.ResponseWriter, r *http.Request) {
	lib := queryParam(r, "lib", "")
	limit, _ := strconv.Atoi(queryParam(r, "limit", "18"))
	sendJSON(w, 200, homeLibLatest(lib, limit))
}

var homeContinueCache struct {
	sync.Mutex
	val map[string]any
}

func cachedHomeContinue() map[string]any {
	homeContinueCache.Lock()
	defer homeContinueCache.Unlock()
	if homeContinueCache.val != nil {
		return homeContinueCache.val
	}
	return map[string]any{"items": []map[string]any{}, "ts": float64(time.Now().Unix()), "sid": ""}
}

func storeHomeContinue(v map[string]any) {
	homeContinueCache.Lock()
	homeContinueCache.val = v
	homeContinueCache.Unlock()
}

func handleHomeContinue(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(queryParam(r, "limit", "20"))
	sendJSON(w, 200, homeContinue(limit))
}

func homeContinue(limit int) map[string]any {
	return homeCacheGet(fmt.Sprintf("continue:%d", limit), 3*time.Minute, func() map[string]any {
		return homeContinueLoad(limit)
	})
}

func homeContinueLoad(limit int) map[string]any {
	if catalogUsableNow() {
		return catalogHomeContinue(limit)
	}
	if limit < 4 {
		limit = 4
	}
	if limit > 30 {
		limit = 30
	}
	empty := map[string]any{"items": []map[string]any{}, "ts": float64(time.Now().Unix()), "sid": ""}
	if !embyDBOK() {
		return cachedHomeContinue()
	}
	q := "select mi.Id as Id, mi.Name as Name, mi.Path as Path, mi.RunTimeTicks as RunTimeTicks, ud.playbackPositionTicks as Pos " +
		"from UserDatas ud join MediaItems mi on mi.UserDataKeyId = ud.UserDataKeyId " +
		"where ud.playbackPositionTicks > 0 and mi.type = 5 order by ud.LastPlayedDateInt desc limit ?"
	rows, err := queryMaps(EmbyDB, q, limit)
	if err != nil {
		return cachedHomeContinue()
	}
	items := []map[string]any{}
	for _, row := range rows {
		id := str(row["Id"])
		if id == "" {
			continue
		}
		pos := intval(row["Pos"])
		if pos <= 0 {
			continue
		}
		dur := intval(row["RunTimeTicks"])
		pct := 0
		if dur > 0 {
			pct = int(float64(pos) / float64(dur) * 100)
			if pct > 99 {
				pct = 99
			}
			if pct < 0 {
				pct = 0
			}
		}
		name := str(row["Name"])
		if name == "" {
			name = filepath.Base(filepath.Dir(str(row["Path"])))
		}
		items = append(items, map[string]any{
			"id": id, "name": name, "lib": embyLibName(str(row["Path"])),
			"num": numOf(name), "poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id),
			"progress": pct, "position_ticks": pos, "duration_ticks": dur,
		})
		if len(items) >= limit {
			break
		}
	}
	if len(items) == 0 {
		return empty
	}
	out := map[string]any{"items": items, "ts": float64(time.Now().Unix()), "sid": embyServerID()}
	storeHomeContinue(out)
	return out
}

func homeLibLatest(libname string, limit int) map[string]any {
	if limit < 4 {
		limit = 4
	}
	if limit > 30 {
		limit = 30
	}
	var lib *Library
	for _, l := range getLibraries() {
		ll := l
		if l.Name == libname {
			lib = &ll
			break
		}
	}
	if lib == nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": float64(time.Now().Unix()), "sid": ""}
	}
	if catalogUsableNow() {
		return catalogHomeLibLatest(libname, limit)
	}
	if lib.Source == "folder" {
		return scanFolderLibrary(*lib, limit)
	}
	homeLibMu.Lock()
	hit, ok := homeLib[libname]
	homeLibMu.Unlock()
	if ok && time.Since(hit.at) < time.Minute {
		items := hit.items
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "lib": libname, "ts": float64(hit.at.Unix()), "sid": embyServerID()}
	}
	pat := strings.TrimRight(lib.Path, "/") + "/%"
	rows, err := queryMaps(EmbyDB, "select Id, Name, Path, DateCreated from MediaItems where type=5 and Path like ? and Images like '%Primary%' order by DateCreated desc limit 120", pat)
	if err != nil {
		return map[string]any{"items": []any{}, "lib": libname, "ts": float64(time.Now().Unix()), "sid": "", "error": err.Error()}
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := str(r["Name"])
		if nm == "" {
			nm = filepath.Base(filepath.Dir(embyHost(str(r["Path"]))))
		}
		if seen[nm] {
			continue
		}
		seen[nm] = true
		ts := intval(r["DateCreated"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		items = append(items, map[string]any{
			"id": str(r["Id"]), "name": nm, "lib": libname, "date": date,
			"num":    numOf(nm),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", str(r["Id"])),
		})
		if len(items) >= 24 {
			break
		}
	}
	// 合并本地索引里还没进 Emby 的新内容（最新的排前面）
	merged := []map[string]any{}
	seen2 := map[string]bool{}
	for _, it := range localHomeItems(libname, 24) {
		nm := str(it["name"])
		if !seen2[nm] {
			seen2[nm] = true
			merged = append(merged, it)
		}
	}
	for _, it := range items {
		nm := str(it["name"])
		if !seen2[nm] {
			seen2[nm] = true
			merged = append(merged, it)
		}
	}
	if len(merged) > 24 {
		merged = merged[:24]
	}
	items = merged
	homeLibMu.Lock()
	homeLib[libname] = homeLibCache{at: time.Now(), items: items}
	homeLibMu.Unlock()
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "lib": libname, "ts": float64(time.Now().Unix()), "sid": embyServerID()}
}

func handleHomeLatest(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(queryParam(r, "limit", "24"))
	sendJSON(w, 200, homeLatest(limit))
}

func homeLatest(limit int) map[string]any {
	return homeCacheGet(fmt.Sprintf("latest:%d", limit), 3*time.Minute, func() map[string]any {
		return homeLatestLoad(limit)
	})
}

func homeLatestLoad(limit int) map[string]any {
	if catalogUsableNow() {
		return catalogHomeLatest(limit)
	}
	if limit < 4 {
		limit = 4
	}
	if limit > 40 {
		limit = 40
	}
	homeLatestCache.Lock()
	if homeLatestCache.val != nil && time.Since(homeLatestCache.at) < time.Minute {
		v := homeLatestCache.val
		homeLatestCache.Unlock()
		items := v["items"].([]map[string]any)
		if len(items) > limit {
			items = items[:limit]
		}
		return map[string]any{"items": items, "ts": v["ts"], "sid": v["sid"], "total": v["total"], "scope": v["scope"]}
	}
	homeLatestCache.Unlock()
	elibs := embyPageLibraries()
	if !embyDBOK() {
		loc := localAllItems(limit)
		if loc == nil {
			loc = []map[string]any{}
		}
		return map[string]any{"items": loc, "ts": float64(time.Now().Unix()), "sid": "", "total": localItemTotal(), "scope": "today"}
	}
	if len(elibs) == 0 {
		loc := localAllItems(limit)
		if loc == nil {
			loc = []map[string]any{}
		}
		return map[string]any{"items": loc, "ts": float64(time.Now().Unix()), "sid": "", "total": localItemTotal(), "scope": "today"}
	}
	conds := []string{}
	args := []any{}
	for _, l := range elibs {
		conds = append(conds, "Path like ?")
		args = append(args, strings.TrimRight(l.Path, "/")+"/%")
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	weekStart := dayStart - 6*86400
	scope := "today"
	cutoff := dayStart
	baseWhere := "type=5 and (" + strings.Join(conds, " or ") + ") and Images like '%Primary%'"
	total := 0
	if r, err := queryOne(EmbyDB, "select count(distinct Name) as n from MediaItems where "+baseWhere+" and DateCreated >= ?", append(args, dayStart)...); err == nil && r != nil {
		total = int(intval(r["n"]))
	}
	if total == 0 {
		scope = "week"
		cutoff = weekStart
		if r, err := queryOne(EmbyDB, "select count(distinct Name) as n from MediaItems where "+baseWhere+" and DateCreated >= ?", append(args, weekStart)...); err == nil && r != nil {
			total = int(intval(r["n"]))
		}
	}
	q := "select Id, Name, Path, DateCreated from MediaItems where " + baseWhere + " and DateCreated >= ? order by DateCreated desc limit 400"
	rows, err := queryMaps(EmbyDB, q, append(args, cutoff)...)
	if err != nil {
		return map[string]any{"items": []any{}, "ts": float64(time.Now().Unix()), "sid": "", "total": total, "scope": scope}
	}
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := str(r["Name"])
		if seen[nm] {
			continue
		}
		seen[nm] = true
		ts := intval(r["DateCreated"])
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		items = append(items, map[string]any{
			"id": str(r["Id"]), "name": nm, "lib": libOfPath(str(r["Path"]), elibs), "date": date,
			"num": numOf(nm), "poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", str(r["Id"])),
		})
		if len(items) >= 40 {
			break
		}
	}
	// 本地索引（Emby 尚未扫到的新内容）排在最前
	merged := []map[string]any{}
	seen2 := map[string]bool{}
	cutoffDate := time.Unix(cutoff, 0).Format("2006-01-02")
	for _, it := range localAllItems(40) {
		if d := str(it["date"]); d != "" && d < cutoffDate {
			continue
		}
		nm := str(it["name"])
		if !seen2[nm] {
			seen2[nm] = true
			merged = append(merged, it)
		}
	}
	for _, it := range items {
		nm := str(it["name"])
		if !seen2[nm] {
			seen2[nm] = true
			merged = append(merged, it)
		}
	}
	if len(merged) > 40 {
		merged = merged[:40]
	}
	items = merged
	full := map[string]any{"items": items, "ts": float64(time.Now().Unix()), "sid": embyServerID(), "total": total, "scope": scope}
	homeLatestCache.Lock()
	homeLatestCache.val = full
	homeLatestCache.at = time.Now()
	homeLatestCache.Unlock()
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	return map[string]any{"items": out, "ts": full["ts"], "sid": full["sid"], "total": full["total"], "scope": full["scope"]}
}

// ---------------- Emby 列表 / 概览 ----------------

var embyFilters = map[string]string{
	"any":      "(Overview is null or Overview = '' or Images is null or Images = '' or Images not like '%Primary%')",
	"overview": "(Overview is null or Overview = '')",
	"poster":   "(Images is null or Images = '' or Images not like '%Primary%')",
	"all":      "1=1",
}

type itemsCacheKey struct {
	lib, f, term string
	page, size   int
}

var (
	itemsCacheMu sync.Mutex
	itemsCache   = map[itemsCacheKey]itemsCacheEntry{}
)

type itemsCacheEntry struct {
	at  time.Time
	val []byte
}

func handleEmbyItems(w http.ResponseWriter, r *http.Request) {
	lib := strings.TrimSpace(queryParam(r, "lib", ""))
	f := queryParam(r, "filter", "any")
	if _, ok := embyFilters[f]; !ok {
		f = "any"
	}
	term := strings.TrimSpace(queryParam(r, "q", ""))
	page := intParam(r, "page", 1, 1, 100000)
	size := intParam(r, "size", 24, 1, 60)
	if catalogUsableNow() {
		sendJSON(w, 200, catalogItems(lib, f, term, page, size))
		return
	}
	ck := itemsCacheKey{lib, f, term, page, size}
	itemsCacheMu.Lock()
	if hit, ok := itemsCache[ck]; ok && time.Since(hit.at) < 2*time.Minute {
		itemsCacheMu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(hit.val)
		return
	}
	itemsCacheMu.Unlock()
	if !embyDBOK() {
		loc := localListItems(lib, f, term)
		items := []map[string]any{}
		if page == 1 {
			items = loc
			if len(items) > size {
				items = items[:size]
			}
		}
		sendJSON(w, 200, map[string]any{"total": len(loc), "page": page, "size": size, "items": items, "sid": ""})
		return
	}
	elibs := embyPageLibraries()
	where := []string{"type=5"}
	args := []any{}
	if len(elibs) == 0 {
		where = append(where, "0")
	} else {
		conds := []string{}
		for _, l := range elibs {
			conds = append(conds, "Path like ?")
			args = append(args, strings.TrimRight(l.Path, "/")+"/%")
		}
		where = append(where, "("+strings.Join(conds, " or ")+")")
	}
	where = append(where, embyFilters[f])
	if lib != "" {
		var hit *Library
		for i := range elibs {
			if elibs[i].Name == lib {
				hit = &elibs[i]
				break
			}
		}
		if hit == nil {
			sendErr(w, 400, "bad lib")
			return
		}
		where = append(where, "Path like ?")
		args = append(args, strings.TrimRight(hit.Path, "/")+"/%")
	}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(Name like ? or Path like ?)")
		args = append(args, like, like)
	}
	wq := strings.Join(where, " and ")
	cnt, err := queryOne(EmbyDB, "select count(*) as n from MediaItems where "+wq, args...)
	if err != nil {
		sendErr(w, 500, err.Error())
		return
	}
	total := intval(cnt["n"])
	locAll := localListItems(lib, f, term)
	total += int64(len(locAll))
	args2 := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := queryMaps(EmbyDB, "select Id, Name, Path, Images, Overview, ProductionYear, PremiereDate from MediaItems where "+wq+" order by Name limit ? offset ?", args2...)
	if err != nil {
		sendErr(w, 500, err.Error())
		return
	}
	mp := map[string][2]any{}
	if features.Mdc {
		mp = mdcDirMap()
	}
	items := []map[string]any{}
	for _, r := range rows {
		path := str(r["Path"])
		folder := filepath.Dir(embyHost(path))
		hasNfo, hasPosterFile := false, false
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				l := strings.ToLower(e.Name())
				if strings.HasSuffix(l, ".nfo") {
					hasNfo = true
				}
				if strings.Contains(l, "poster") {
					hasPosterFile = true
				}
			}
		}
		var mdcID any
		mdcNum := ""
		if m, ok := mp[folder]; ok {
			mdcID = m[0]
			mdcNum = str(m[1])
		}
		nm := str(r["Name"])
		if nm == "" {
			nm = filepath.Base(folder)
		}
		items = append(items, map[string]any{
			"id": str(r["Id"]), "name": nm, "path": path, "folder": folder,
			"lib": libOfPath(path, elibs), "num": numOf(nm),
			"has_poster":   strings.Contains(str(r["Images"]), "Primary"),
			"has_overview": strings.TrimSpace(str(r["Overview"])) != "",
			"has_nfo":      hasNfo, "has_poster_file": hasPosterFile,
			"mdc_id": mdcID, "mdc_number": mdcNum,
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", str(r["Id"])),
		})
	}
	if page == 1 && len(locAll) > 0 {
		merged := append(append([]map[string]any{}, locAll...), items...)
		if len(merged) > size {
			merged = merged[:size]
		}
		items = merged
	}
	payload := map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": embyServerID()}
	b, _ := marshalNoEscape(payload)
	itemsCacheMu.Lock()
	itemsCache[ck] = itemsCacheEntry{at: time.Now(), val: b}
	if len(itemsCache) > 300 {
		for k := range itemsCache {
			delete(itemsCache, k)
			if len(itemsCache) <= 200 {
				break
			}
		}
	}
	itemsCacheMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Write(b)
}

var (
	embyOvCache = struct {
		sync.Mutex
		at  time.Time
		val map[string]any
	}{}
)

func handleEmbyOverview(w http.ResponseWriter, r *http.Request) {
	force := queryParam(r, "force", "") == "1"
	sendJSON(w, 200, embyOverview(force))
}

func embyOverview(force bool) map[string]any {
	if catalogUsableNow() {
		return catalogOverview()
	}
	embyOvCache.Lock()
	if !force && embyOvCache.val != nil && time.Since(embyOvCache.at) < 2*time.Minute {
		v := embyOvCache.val
		embyOvCache.Unlock()
		return v
	}
	embyOvCache.Unlock()
	elibs := []Library{}
	if embyDBOK() {
		elibs = embyPageLibraries()
	}
	libsOut := []map[string]any{}
	total, np, no := int64(0), int64(0), int64(0)
	for _, l := range elibs {
		pat := strings.TrimRight(l.Path, "/") + "/%"
		r, err := queryOne(EmbyDB, "select count(*) as c, sum(case when Images is null or Images='' or Images not like '%Primary%' then 1 else 0 end) as np, sum(case when Overview is null or Overview='' then 1 else 0 end) as no from MediaItems where type=5 and Path like ?", pat)
		if err != nil || r == nil {
			continue
		}
		x := map[string]any{"name": l.Name, "total": intval(r["c"]), "no_poster": intval(r["np"]), "no_overview": intval(r["no"])}
		if intval(r["c"]) <= 0 {
			continue
		}
		libsOut = append(libsOut, x)
		total += intval(r["c"])
		np += intval(r["np"])
		no += intval(r["no"])
	}
	// 合并本地索引（还没进 Emby 的新内容）
	lc := localLibCounts()
	idxByName := map[string]int{}
	for i, x := range libsOut {
		idxByName[str(x["name"])] = i
	}
	for name, c := range lc {
		if c[0] <= 0 {
			continue
		}
		if i, ok := idxByName[name]; ok {
			libsOut[i]["total"] = intval(libsOut[i]["total"]) + c[0]
			libsOut[i]["no_poster"] = intval(libsOut[i]["no_poster"]) + c[1]
			libsOut[i]["no_overview"] = intval(libsOut[i]["no_overview"]) + c[2]
		} else {
			libsOut = append(libsOut, map[string]any{"name": name, "total": c[0], "no_poster": c[1], "no_overview": c[2]})
		}
		total += c[0]
		np += c[1]
		no += c[2]
	}
	out := map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libsOut, "ts": float64(time.Now().Unix())}
	embyOvCache.Lock()
	embyOvCache.val = out
	embyOvCache.at = time.Now()
	embyOvCache.Unlock()
	return out
}

// ---------------- 图片 ----------------

func serveFile(w http.ResponseWriter, r *http.Request, hp string) {
	ct := guessType(hp)
	st, err := os.Stat(hp)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	f, err := os.Open(hp)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, filepath.Base(hp), st.ModTime(), f)
}

func guessType(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".webm":
		return "video/webm"
	case ".ts":
		return "video/mp2t"
	case ".js":
		return "application/javascript"
	}
	return "application/octet-stream"
}

func handleEmbyPoster(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	if catalogUsableNow() {
		if fid := intval(queryParam(r, "fid", "")); fid > 0 {
			if p := catalogArtworkPathFile(iid, "poster", fid); p != "" {
				serveFile(w, r, p)
				return
			}
		}
		if p := catalogArtworkPath(iid, "poster"); p != "" {
			serveFile(w, r, p)
			return
		}
		if catalogItemByPublic(iid) != nil {
			http.Error(w, "not found", 404)
			return
		}
	}
	if row := itemRow(iid); row != nil {
		if hp := imagesLocal(row)["Primary"]; hp != "" && fileExists(hp) {
			serveFile(w, r, hp)
			return
		}
		folder := filepath.Dir(mediaHostFile(str(row["Path"])))
		if dirExists(folder) {
			if ents, err := os.ReadDir(folder); err == nil {
				files := []string{}
				for _, e := range ents {
					files = append(files, e.Name())
				}
				if p := findPoster(folder, files); p != "" && fileExists(p) {
					serveFile(w, r, p)
					return
				}
			}
		}
	}
	params := url.Values{"maxHeight": {"420"}, "quality": {"90"}}
	if _, b, err := embyAPI(fmt.Sprintf("/Items/%s/Images/Primary", iid), "GET", params, nil, 10*time.Second); err == nil && len(b) > 0 {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(b)
		return
	}
	http.Error(w, "not found", 404)
}

func handleEmbyImage(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	kind := queryParam(r, "kind", "backdrop")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	if catalogUsableNow() {
		k := "backdrop"
		if kind == "poster" {
			k = "poster"
		}
		if p := catalogArtworkPath(iid, k); p != "" {
			serveFile(w, r, p)
			return
		}
		if catalogItemByPublic(iid) != nil {
			http.Error(w, "not found", 404)
			return
		}
	}
	if row := itemRow(iid); row != nil {
		imgs := imagesLocal(row)
		hp := imgs["Backdrop"]
		if kind == "poster" {
			hp = imgs["Primary"]
		}
		if hp == "" {
			folder := filepath.Dir(mediaHostFile(str(row["Path"])))
			keys := []string{"fanart", "backdrop", "thumb"}
			if kind == "poster" {
				keys = []string{"poster", "folder", "cover"}
			}
			hp = findArt(folder, keys)
		}
		if hp != "" && fileExists(hp) {
			serveFile(w, r, hp)
			return
		}
	}
	kindName := "Backdrop"
	if kind == "poster" {
		kindName = "Primary"
	}
	params := url.Values{"maxHeight": {"720"}, "quality": {"85"}}
	if _, b, err := embyAPI(fmt.Sprintf("/Items/%s/Images/%s", iid, kindName), "GET", params, nil, 10*time.Second); err == nil && len(b) > 0 {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(b)
		return
	}
	http.Error(w, "not found", 404)
}

// ---------------- 剧照 / 演员头像 ----------------

func embyShotFiles(iid string) []string {
	if catalogUsableNow() {
		if files := catalogShotFiles(iid); len(files) > 0 {
			return files
		}
		if catalogItemByPublic(iid) != nil {
			return nil
		}
	}
	row := itemRow(iid)
	if row == nil {
		return nil
	}
	hp := mediaHostFile(str(row["Path"]))
	folder := filepath.Dir(hp)
	ents, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	names := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		lf := strings.ToLower(e.Name())
		if !(strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")) {
			continue
		}
		for _, k := range []string{"fanart", "backdrop", "thumb", "shot", "still", "scene", "screenshot"} {
			if strings.Contains(lf, k) {
				names = append(names, filepath.Join(folder, e.Name()))
				break
			}
		}
	}
	sort.Strings(names)
	return names
}

func handleEmbyShots(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	files := embyShotFiles(iid)
	items := []map[string]any{}
	for i, f := range files {
		items = append(items, map[string]any{"url": fmt.Sprintf("/api/emby/shot?id=%s&n=%d", iid, i), "file": filepath.Base(f)})
	}
	sendJSON(w, 200, map[string]any{"items": items})
}

func handleEmbyShot(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	n, _ := strconv.Atoi(queryParam(r, "n", "0"))
	files := embyShotFiles(iid)
	if n < 0 || n >= len(files) {
		http.Error(w, "not found", 404)
		return
	}
	serveFile(w, r, files[n])
}

func handleEmbyActor(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(queryParam(r, "name", ""))
	if name == "" {
		http.Error(w, "not found", 404)
		return
	}
	row, _ := queryOne(DBFile, "select avatar_path from actress_profile where canonical_name = ? limit 1", name)
	if row == nil {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(name)
		row, _ = queryOne(DBFile, `select avatar_path from actress_profile where aliases like ? escape '\' limit 1`, "%"+esc+"%")
	}
	if row == nil || str(row["avatar_path"]) == "" {
		http.Error(w, "not found", 404)
		return
	}
	hp := filepath.Join(ActorPhotos, filepath.Base(str(row["avatar_path"])))
	if !fileExists(hp) {
		http.Error(w, "not found", 404)
		return
	}
	serveFile(w, r, hp)
}

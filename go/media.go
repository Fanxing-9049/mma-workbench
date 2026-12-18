package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	psTokMu sync.Mutex
	psTok   = struct {
		at time.Time
		v  string
	}{}
	cdnMu    sync.Mutex
	cdnCache = map[string]cdnEntry{}
	locMu    sync.Mutex
	locCache = map[string]locEntry{}
)

type cdnEntry struct {
	at time.Time
	v  string
}

type locEntry struct {
	at time.Time
	v  string
}

var (
	psUserRe = regexp.MustCompile(`(?m)^\s*username:\s*(\S+)`)
	psPassRe = regexp.MustCompile(`(?mi)^\s*password:\s*(\S+)`)
)

func psAdmin() (string, string) {
	b, err := os.ReadFile(PSConfig)
	if err != nil {
		return "admin", ""
	}
	txt := string(b)
	u, p := "admin", ""
	if m := psUserRe.FindStringSubmatch(txt); len(m) > 1 {
		u = strings.Trim(m[1], `"'`)
	}
	if m := psPassRe.FindStringSubmatch(txt); len(m) > 1 {
		p = strings.Trim(m[1], `"'`)
	}
	return u, p
}

func psToken(force bool) (string, error) {
	psTokMu.Lock()
	defer psTokMu.Unlock()
	if !force && psTok.v != "" && time.Since(psTok.at) < 6*time.Hour {
		return psTok.v, nil
	}
	u, p := psAdmin()
	body, _ := json.Marshal(map[string]string{"username": u, "password": p})
	cl := &http.Client{Timeout: 6 * time.Second}
	resp, err := cl.Post(PSURL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil {
		return "", err
	}
	tok := str(d["token"])
	psTok.v = tok
	psTok.at = time.Now()
	return tok, nil
}

func psClearStrmCache() {
	tok, err := psToken(false)
	if err != nil || tok == "" {
		return
	}
	req, _ := http.NewRequest("DELETE", PSURL+"/api/strm302/cache", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	cl := &http.Client{Timeout: 5 * time.Second}
	resp, err := cl.Do(req)
	if err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

func cdnURLOK(u, ua string) bool {
	if u == "" {
		return false
	}
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Range", "bytes=0-0")
	cl := &http.Client{Timeout: 4 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	return resp.StatusCode < 400 || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable
}

func psCdnURL(pickcode, ua string) string {
	key := pickcode + "|" + ua
	cdnMu.Lock()
	if e, ok := cdnCache[key]; ok && time.Since(e.at) < 90*time.Second {
		cdnMu.Unlock()
		return e.v
	}
	cdnMu.Unlock()
	if ua == "" {
		ua = "Mozilla/5.0"
	}
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := psToken(attempt == 1)
		if err != nil || tok == "" {
			continue
		}
		req, _ := http.NewRequest("GET", PSURL+"/api/strm302/url?pickcode="+url.QueryEscape(pickcode), nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("User-Agent", ua)
		cl := &http.Client{Timeout: 8 * time.Second}
		resp, err := cl.Do(req)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		code := resp.StatusCode
		resp.Body.Close()
		if code == 401 || code == 403 {
			continue
		}
		var d map[string]any
		if json.Unmarshal(b, &d) == nil {
			if u := str(d["url"]); u != "" {
				if !cdnURLOK(u, ua) {
					psClearStrmCache()
					continue
				}
				cdnMu.Lock()
				cdnCache[key] = cdnEntry{at: time.Now(), v: u}
				if len(cdnCache) > 400 {
					n := 0
					for k := range cdnCache {
						delete(cdnCache, k)
						n++
						if n > 100 {
							break
						}
					}
				}
				cdnMu.Unlock()
				return u
			}
		}
	}
	return ""
}

func handleStream(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	ver := queryParam(r, "ver", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	baseHost := ""
	fromCatalog := false
	if catalogUsableNow() {
		baseHost = catalogHostFile(iid, ver)
		if baseHost != "" {
			fromCatalog = true
		}
	}
	if baseHost == "" {
		row := itemRow(iid)
		if row == nil {
			sendErr(w, 404, "item not found")
			return
		}
		baseHost = mediaHostFile(str(row["Path"]))
	}
	hostFile := baseHost
	if ver != "" && !fromCatalog {
		cand := filepath.Join(filepath.Dir(baseHost), filepath.Base(ver))
		if fileExists(cand) {
			hostFile = cand
		}
	}
	src := srcForHostFile(hostFile)
	inner := ""
	if strings.HasPrefix(src, "/api/emby/media") {
		u, _ := url.Parse(src)
		inner = u.Query().Get("u")
	} else if strings.HasPrefix(src, "http") {
		inner = src
	}
	pick := ""
	if inner != "" {
		if iu, err := url.Parse(inner); err == nil {
			pick = iu.Query().Get("pickcode")
		}
	}
	ua := r.Header.Get("User-Agent")
	loc := ""
	if pick != "" {
		loc = psCdnURL(pick, ua)
	}
	if loc == "" && inner != "" && strings.Contains(inner, "/api/strm302/") {
		loc = inner
	}
	if loc == "" {
		sendErr(w, 404, "no stream")
		return
	}
	w.Header().Set("Location", loc)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", "0")
	w.WriteHeader(302)
}

func handleEmbyStream(w http.ResponseWriter, r *http.Request) {
	iid := queryParam(r, "id", "")
	msid := queryParam(r, "msid", "")
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	tok := embyToken()
	if tok == "" {
		sendErr(w, 502, "emby token unavailable")
		return
	}
	base := strings.TrimRight(EmbyURL, "/")
	if base == "" {
		base = "http://127.0.0.1:8096"
	}
	up := fmt.Sprintf("%s/Videos/%s/stream?Static=true&MediaSourceId=%s&api_key=%s", base, iid, url.QueryEscape(msid), url.QueryEscape(tok))
	method := http.MethodGet
	if r.Method == http.MethodHead {
		method = http.MethodHead
	}
	req, err := http.NewRequestWithContext(r.Context(), method, up, nil)
	if err != nil {
		sendErr(w, 502, "upstream request failed")
		return
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := (&http.Client{}).Do(req)
	if err != nil || resp == nil {
		sendErr(w, 502, "upstream error")
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

// ---------------- 本地文件流（Range） ----------------

func handleLocalStream(w http.ResponseWriter, r *http.Request) {
	p := queryParam(r, "p", "")
	if p == "" {
		sendErr(w, 400, "bad path")
		return
	}
	hp, err := filepath.EvalSymlinks(p)
	if err != nil {
		hp = p
	}
	if !allowedMediaFile(hp) || !fileExists(hp) || !isVideo(filepath.Base(hp)) {
		http.Error(w, `{"error":"not found"}`, 404)
		return
	}
	st, err := os.Stat(hp)
	if err != nil {
		http.Error(w, `{"error":"not found"}`, 404)
		return
	}
	size := st.Size()
	ctype := guessType(hp)
	if ctype == "application/octet-stream" {
		ctype = "video/mp4"
	}
	start, end := int64(0), size-1
	code := 200
	rng := r.Header.Get("Range")
	if strings.HasPrefix(rng, "bytes=") {
		spec := strings.Split(strings.TrimPrefix(rng, "bytes="), ",")[0]
		spec = strings.TrimSpace(spec)
		a, b, _ := strings.Cut(spec, "-")
		if a == "" {
			if n, err := strconv.ParseInt(b, 10, 64); err == nil {
				start = size - n
				if start < 0 {
					start = 0
				}
			}
		} else {
			start, _ = strconv.ParseInt(a, 10, 64)
			if b != "" {
				if n, err := strconv.ParseInt(b, 10, 64); err == nil && n < size-1 {
					end = n
				}
			}
		}
		if start > end || start >= size {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(416)
			return
		}
		code = 206
	}
	f, err := os.Open(hp)
	if err != nil {
		http.Error(w, `{"error":"not found"}`, 404)
		return
	}
	defer f.Close()
	if r.Method != http.MethodHead && start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			http.Error(w, `{"error":"seek failed"}`, 500)
			return
		}
	}
	length := end - start + 1
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if code == 206 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	io.CopyN(w, f, length)
}

// ---------------- 115 CDN 代理（兜底） ----------------

var cdnHTTP = &http.Client{
	Timeout: 0,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func strm302Location(rawURL string, timeout time.Duration) string {
	cl := &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "curl/7.88.1")
	req.Header.Set("Accept", "*/*")
	resp, err := cl.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode == 301 || resp.StatusCode == 302 || resp.StatusCode == 303 || resp.StatusCode == 307 || resp.StatusCode == 308 {
		return resp.Header.Get("Location")
	}
	return ""
}

func strm302LocationCached(rawURL string, force bool) string {
	u, _ := url.Parse(rawURL)
	key := u.Query().Get("pickcode")
	if key == "" {
		key = rawURL
	}
	locMu.Lock()
	if !force {
		if e, ok := locCache[key]; ok && time.Since(e.at) < 90*time.Second {
			locMu.Unlock()
			return e.v
		}
	}
	locMu.Unlock()
	loc := strm302Location(rawURL, 20*time.Second)
	if loc != "" {
		locMu.Lock()
		locCache[key] = locEntry{at: time.Now(), v: loc}
		locMu.Unlock()
	}
	return loc
}

func cdnOpen(rawURL, rng string) (*http.Response, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "curl/7.88.1")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	cl := &http.Client{
		Timeout: 60 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirect scheme not allowed: %s", req.URL.Scheme)
			}
			if !proxyHostAllowed(req.URL) {
				return fmt.Errorf("redirect host not allowed: %s", req.URL.Host)
			}
			return nil
		},
	}
	return cl.Do(req)
}

func mediaURLAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return proxyHostAllowed(u)
}

func localHostName(host string) bool {
	h := strings.ToLower(strings.Trim(host, "[]"))
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.Equal(ip) {
			return true
		}
	}
	return false
}

func proxyHostAllowed(pu *url.URL) bool {
	host := strings.ToLower(pu.Hostname())
	if len(ProxyAllow) > 0 {
		return ProxyAllow[pu.Hostname()]
	}
	if strings.HasSuffix(host, ".115cdn.net") || host == "115cdn.net" ||
		strings.HasSuffix(host, ".115.com") || host == "115.com" {
		return true
	}
	if u, err := url.Parse(PSURL); err == nil && strings.EqualFold(u.Host, pu.Host) {
		return true
	}
	// 兼容 .strm 里写成本机局域网 IP 的 strm302 地址；仅允许本机地址，不再对任意 host:8080 放行。
	if pu.Port() == "8080" && strings.Contains(pu.Path, "/api/strm302/") {
		if u, err := url.Parse(PSURL); err == nil && strings.EqualFold(u.Hostname(), pu.Hostname()) {
			return true
		}
		if localHostName(pu.Hostname()) {
			return true
		}
	}
	return false
}

func handleEmbyMedia(w http.ResponseWriter, r *http.Request) {
	up := queryParam(r, "u", "")
	pu, err := url.Parse(up)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
		sendErr(w, 400, "bad url")
		return
	}
	if !proxyHostAllowed(pu) {
		sendErr(w, 400, "host not allowed")
		return
	}
	rng := r.Header.Get("Range")
	var resp *http.Response
	if strings.Contains(pu.Path, "/api/strm302/") {
		loc := strm302LocationCached(up, false)
		if loc != "" && !mediaURLAllowed(loc) {
			sendErr(w, 502, "redirect host not allowed")
			return
		}
		target := loc
		if target == "" {
			target = up
		}
		resp, err = cdnOpen(target, rng)
		if err == nil && loc != "" && (resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404) {
			resp.Body.Close()
			loc = strm302LocationCached(up, true)
			if loc != "" && !mediaURLAllowed(loc) {
				sendErr(w, 502, "redirect host not allowed")
				return
			}
			target = loc
			if target == "" {
				target = up
			}
			resp, err = cdnOpen(target, rng)
		}
	} else {
		resp, err = cdnOpen(up, rng)
	}
	if err != nil || resp == nil {
		sendErr(w, 502, "upstream error")
		return
	}
	defer resp.Body.Close()
	ctype := resp.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if ctype == "application/octet-stream" || ctype == "binary/octet-stream" {
		ct := guessType(pu.Path)
		if ct != "application/octet-stream" {
			ctype = ct
		} else {
			ctype = "video/mp4"
		}
	}
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	io.Copy(w, resp.Body)
}

// ---------------- 播放进度 ----------------

func handleEmbyProgress(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	iid := str(req["id"])
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	ticks := intval(req["ticks"])
	durTicks := intval(req["duration_ticks"])
	ver := str(req["ver"])
	stopped, _ := req["stopped"].(bool)
	if stopped {
		progSet(iid, ver, 0)
	} else {
		progSet(iid, ver, ticks)
	}
	if catalogUsableNow() && catalogItemByPublic(iid) != nil {
		catalogProgressSave(iid, ver, ticks, durTicks, stopped)
		sendJSON(w, 200, map[string]any{"ok": true, "local": true, "catalog": true})
		return
	}
	if !embyIsUp() {
		sendJSON(w, 200, map[string]any{"ok": true, "local": true, "emby": false})
		return
	}
	paused, _ := req["paused"].(bool)
	body := map[string]any{
		"ItemId": iid, "MediaSourceId": str(req["msid"]), "PlaySessionId": str(req["session"]),
		"PositionTicks": ticks, "CanSeek": true, "IsPaused": paused, "IsMuted": false,
	}
	path := "/Sessions/Playing/Progress"
	if stopped {
		body["EventName"] = "Stop"
		path = "/Sessions/Playing/Stopped"
	} else {
		body["EventName"] = "TimeUpdate"
	}
	b, _ := json.Marshal(body)
	rq, _ := http.NewRequest("POST", EmbyURL+path, bytes.NewReader(b))
	rq.Header.Set("X-Emby-Token", embyUserToken())
	rq.Header.Set("Content-Type", "application/json")
	cl := &http.Client{Timeout: 6 * time.Second}
	resp, err := cl.Do(rq)
	if err != nil {
		sendJSON(w, 200, map[string]any{"ok": true, "local": true, "error": err.Error()})
		return
	}
	resp.Body.Close()
	sendJSON(w, 200, map[string]any{"ok": true, "local": true, "code": resp.StatusCode})
}

// ---------------- Emby 操作 ----------------

func handleEmbyAction(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	act := str(req["action"])
	iid := str(req["id"])
	fileID := intval(req["file_id"])
	if !idRe.MatchString(iid) {
		sendErr(w, 400, "bad id")
		return
	}
	if catalogUsableNow() && catalogItemByPublic(iid) != nil && (act == "favorite" || act == "unfavorite" || act == "played" || act == "unplayed") {
		if catalogAction(iid, act, fileID) {
			sendJSON(w, 200, map[string]any{"ok": true, "local": true, "catalog": true, "file_id": fileID})
			return
		}
	}
	switch act {
	case "favorite", "unfavorite", "played", "unplayed":
		uid := embyUserID()
		if uid == "" {
			sendErr(w, 502, "拿不到 Emby 用户")
			return
		}
		base := fmt.Sprintf("/Users/%s/FavoriteItems/%s", url.QueryEscape(uid), iid)
		method := "POST"
		if act == "unfavorite" {
			method = "DELETE"
		} else if act == "played" {
			base = fmt.Sprintf("/Users/%s/PlayedItems/%s", url.QueryEscape(uid), iid)
		} else if act == "unplayed" {
			base = fmt.Sprintf("/Users/%s/PlayedItems/%s", url.QueryEscape(uid), iid)
			method = "DELETE"
		}
		code, _, err := embyAPI(base, method, nil, nil, 10*time.Second)
		if err != nil && code == 0 {
			sendErr(w, 502, "Emby 返回错误")
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "code": code})
	case "refresh":
		params := url.Values{"MetadataRefreshMode": {"FullRefresh"}, "ImageRefreshMode": {"FullRefresh"}, "ReplaceAllMetadata": {"false"}, "ReplaceAllImages": {"false"}, "Recursive": {"false"}}
		code, _, err := embyAPI(fmt.Sprintf("/Items/%s/Refresh", iid), "POST", params, nil, 60*time.Second)
		if err != nil && code == 0 {
			sendErr(w, 502, "Emby 返回错误")
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "code": code})
	case "nfo_push":
		row, _ := queryOne(EmbyDB, "select Path from MediaItems where Id = ?", iid)
		if row == nil || str(row["Path"]) == "" {
			sendErr(w, 404, "item not found")
			return
		}
		folder := filepath.Dir(embyHost(str(row["Path"])))
		stem := strings.TrimSuffix(filepath.Base(str(row["Path"])), filepath.Ext(str(row["Path"])))
		nfo := parseNfoFolder(folder, stem)
		if nfo == nil {
			sendErr(w, 400, "目录里没有 NFO 文件")
			return
		}
		changed := []string{}
		plot := str(nfo["plot"])
		genres := nfoArr(nfo, "genres")
		prem := str(nfo["premiered"])
		year := str(nfo["year"])
		if plot != "" || len(genres) > 0 || prem != "" || year != "" {
			_, usersB, err := embyAPI("/Users", "GET", nil, nil, 60*time.Second)
			if err != nil {
				sendErr(w, 502, "拿不到 Emby 用户")
				return
			}
			var users []map[string]any
			json.Unmarshal(usersB, &users)
			uid := ""
			if len(users) > 0 {
				uid = str(users[0]["Id"])
			}
			if uid == "" {
				sendErr(w, 502, "拿不到 Emby 用户")
				return
			}
			dto, err := embyAPIJSON(fmt.Sprintf("/Users/%s/Items/%s", url.QueryEscape(uid), iid), "GET", nil, nil, 60*time.Second)
			if err != nil {
				sendErr(w, 502, "Emby 返回错误")
				return
			}
			if plot != "" {
				dto["Overview"] = plot
				changed = append(changed, "Overview")
			}
			if len(genres) > 0 {
				dto["Genres"] = genres
				gi := []map[string]any{}
				for _, g := range genres {
					gi = append(gi, map[string]any{"Name": g})
				}
				dto["GenreItems"] = gi
				changed = append(changed, "Genres")
			}
			if prem != "" {
				dto["PremiereDate"] = prem + "T00:00:00.0000000Z"
				changed = append(changed, "PremiereDate")
			}
			if year != "" {
				dto["ProductionYear"], _ = strconv.Atoi(year)
				changed = append(changed, "ProductionYear")
			}
			embyAPI(fmt.Sprintf("/Items/%s", iid), "POST", nil, dto, 60*time.Second)
		}
		sendJSON(w, 200, map[string]any{"ok": true, "changed": changed, "nfo": str(nfo["file"]), "empty_plot": plot == ""})
	case "mdc_add":
		if !features.Mdc {
			sendErr(w, 400, "MDCNG 未启用")
			return
		}
		if !catalogUsableNow() || catalogItemByPublic(iid) == nil {
			sendErr(w, 404, "item not found")
			return
		}
		code, body, errMsg, jobID := mdcAddCatalogItem(iid)
		if errMsg != "" {
			sendJSON(w, code, map[string]any{"error": errMsg, "body": body})
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "job_id": jobID, "code": code, "body": body})
	case "mdc_restart":
		if !features.Mdc {
			sendErr(w, 400, "MDCNG 未启用")
			return
		}
		if catalogUsableNow() && catalogItemByPublic(iid) != nil {
			code, body, errMsg, tid := mdcRestartCatalogItem(iid)
			if errMsg != "" {
				sendJSON(w, code, map[string]any{"error": errMsg, "body": body})
				return
			}
			sendJSON(w, 200, map[string]any{"ok": true, "mdc_id": tid, "code": code, "body": body})
			return
		}
		row, _ := queryOne(EmbyDB, "select Path from MediaItems where Id = ?", iid)
		if row == nil || str(row["Path"]) == "" {
			sendErr(w, 404, "item not found")
			return
		}
		folder := filepath.Dir(embyHost(str(row["Path"])))
		m, ok := mdcDirMap()[folder]
		if !ok {
			sendErr(w, 404, "没有匹配到 MDC 任务")
			return
		}
		if r2, err := queryOne(DBFile, "select source_path from task where id = ?", m[0]); err == nil && r2 != nil {
			src := ""
			if hp, ok := hostPath(str(r2["source_path"])); ok {
				src = hp
			}
			if src == "" || !fileExists(src) {
				sendErr(w, 409, "源文件已不在 MDCNG 监控目录，MDC 重刮会失败；请改用 Emby 刷新或 NFO 回写")
				return
			}
		}
		code, text := mdcCall("POST", fmt.Sprintf("/api/tasks/%d/restart", intval(m[0])), map[string]any{})
		if len(text) > 300 {
			text = text[:300]
		}
		sendJSON(w, 200, map[string]any{"ok": code < 400, "mdc_id": m[0], "code": code, "body": text})
	default:
		sendErr(w, 400, "unknown action")
	}
}

func parseNfoFolder(folder, stem string) map[string]any {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var nfos []string
	for _, e := range ents {
		if strings.HasSuffix(strings.ToLower(e.Name()), ".nfo") {
			nfos = append(nfos, e.Name())
		}
	}
	if len(nfos) == 0 {
		return nil
	}
	if stem != "" {
		var pref []string
		for _, n := range nfos {
			if strings.TrimSuffix(n, ".nfo") == stem {
				pref = append(pref, n)
			}
		}
		for _, n := range nfos {
			if !containsStr(pref, n) {
				pref = append(pref, n)
			}
		}
		nfos = pref
	}
	var first, best map[string]any
	for _, fn := range nfos {
		b, err := os.ReadFile(filepath.Join(folder, fn))
		if err != nil {
			continue
		}
		t := string(b)
		o := map[string]any{"plot": "", "genres": []string{}, "title": "", "premiered": nil, "year": nil, "file": fn}
		if m := regexp.MustCompile(`(?s)<plot>(.*?)</plot>`).FindStringSubmatch(t); len(m) > 1 {
			o["plot"] = cleanPlot(m[1])
		}
		genres := []string{}
		for _, g := range regexp.MustCompile(`<genre>([^<]+)</genre>`).FindAllStringSubmatch(t, -1) {
			if strings.TrimSpace(g[1]) != "" {
				genres = append(genres, strings.TrimSpace(g[1]))
			}
		}
		o["genres"] = genres
		if m := regexp.MustCompile(`(?s)<title>(.*?)</title>`).FindStringSubmatch(t); len(m) > 1 {
			o["title"] = cleanPlot(m[1])
		}
		if m := regexp.MustCompile(`<premiered>(\d{4}-\d{2}-\d{2})`).FindStringSubmatch(t); len(m) > 1 {
			o["premiered"] = m[1]
		}
		if m := regexp.MustCompile(`<year>(\d{4})</year>`).FindStringSubmatch(t); len(m) > 1 {
			o["year"], _ = strconv.Atoi(m[1])
		}
		if first == nil {
			first = o
		}
		if str(o["plot"]) != "" {
			best = o
			break
		}
	}
	out := best
	if out == nil {
		out = first
	}
	if out == nil {
		return nil
	}
	if best != nil && first != nil && fmt.Sprintf("%p", best) != fmt.Sprintf("%p", first) {
		if len(nfoArr(out, "genres")) == 0 {
			out["genres"] = nfoArr(first, "genres")
		}
		if out["premiered"] == nil {
			out["premiered"] = first["premiered"]
		}
		if out["year"] == nil {
			out["year"] = first["year"]
		}
	}
	return out
}

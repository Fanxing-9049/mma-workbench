package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ---- path mapping ----

// hostPath maps a container/display path prefix to its host path.
// The input is cleaned first so ".." segments cannot escape a mapped root
// (fixes the /img?p= traversal of the Python version).
func (s *Server) hostPath(p string) string {
	h, _, ok := s.hostPathRoot(p)
	if !ok {
		return ""
	}
	return h
}

// hostPathRoot returns the mapped host path and the matched host root prefix.
func (s *Server) hostPathRoot(p string) (string, string, bool) {
	if p == "" {
		return "", "", false
	}
	trailing := strings.HasSuffix(p, "/")
	cp := path.Clean("/" + strings.TrimPrefix(p, "/"))
	if trailing && cp != "/" {
		cp += "/"
	}
	for _, m := range s.cfg.PathMap {
		if strings.TrimSpace(m.Host) == "" || m.Container == "" {
			continue
		}
		if strings.HasPrefix(cp, m.Container) {
			return m.Host + strings.TrimPrefix(cp, m.Container), m.Host, true
		}
	}
	return "", "", false
}

func (s *Server) embyHost(p string) string {
	if strings.HasPrefix(p, s.cfg.EmbyMediaPrefix) {
		return s.cfg.EmbyMediaHost + p[len(s.cfg.EmbyMediaPrefix):]
	}
	return p
}

func (s *Server) resolveHostPath(p string) string {
	if strings.HasPrefix(p, "/Media/") {
		return s.embyHost(p)
	}
	if hp := s.hostPath(p); hp != "" {
		return hp
	}
	return p
}

// ---- libraries ----

func defaultLibPaths() ([]string, []string) {
	var names, paths []string
	for c := 'A'; c <= 'Z'; c++ {
		names = append(names, "小姐姐"+string(c))
		paths = append(paths, "/Media/115/R+18/JAV/"+string(c))
	}
	names = append(names, "洋马")
	paths = append(paths, "/Media/115/R+18/大洋马")
	return names, paths
}

func (s *Server) defaultLibraries() []Library {
	names, paths := defaultLibPaths()
	out := make([]Library, 0, len(names))
	for i := range names {
		out = append(out, Library{Name: names[i], Source: "emby", Path: paths[i], HomeRail: true, EmbyPage: true})
	}
	return out
}

func (s *Server) normalizeLibPath(p, source string) (string, bool) {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	if source == "emby" {
		if strings.HasPrefix(p, s.cfg.EmbyMediaPrefix) {
			return p, true
		}
		if strings.HasPrefix(p, s.cfg.EmbyMediaHost) {
			return s.cfg.EmbyMediaPrefix + p[len(s.cfg.EmbyMediaHost):], true
		}
		var hp string
		if p != "/" {
			hp = s.hostPath(p + "/")
		}
		if hp != "" && strings.HasPrefix(hp, s.cfg.EmbyMediaHost) {
			return s.cfg.EmbyMediaPrefix + strings.TrimRight(hp[len(s.cfg.EmbyMediaHost):], "/"), true
		}
		return "", false
	}
	return p, true
}

func (s *Server) cleanLib(x any) (Library, bool) {
	m := asMap(x)
	if m == nil {
		return Library{}, false
	}
	name := strings.TrimSpace(pyStr(orEmpty(m["name"])))
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	src := strings.TrimSpace(pyStr(orEmpty(m["source"])))
	if src == "" {
		src = "emby"
	}
	rawPath := strings.TrimSpace(pyStr(orEmpty(m["path"])))
	if name == "" || (src != "emby" && src != "folder" && src != "local") || !strings.HasPrefix(rawPath, "/") {
		return Library{}, false
	}
	np, ok := s.normalizeLibPath(rawPath, src)
	if !ok {
		return Library{}, false
	}
	homeRail := true
	if v, exists := m["home_rail"]; exists {
		homeRail = pyTruthy(v)
	}
	embyPage := src == "emby"
	if v, exists := m["emby_page"]; exists {
		embyPage = pyTruthy(v)
	}
	return Library{Name: name, Source: src, Path: np, HomeRail: homeRail, EmbyPage: embyPage}, true
}

func (s *Server) getLibraries() []Library {
	cfg := s.cfgStore.load()
	if raw, ok := cfg["libraries"]; ok && raw != nil {
		if arr, isList := raw.([]any); isList {
			out := []Library{}
			seen := map[string]bool{}
			for _, x := range arr {
				if c, ok := s.cleanLib(x); ok && !seen[c.Name] {
					seen[c.Name] = true
					out = append(out, c)
				}
			}
			return out
		}
	}
	if !pyTruthy(cfg["emby"]) && !pyTruthy(cfg["home"]) {
		return []Library{}
	}
	eRaw := asMap(cfg["emby"])["libs"]
	hRaw := asMap(cfg["home"])["rails"]
	eList, eIsList := eRaw.([]any)
	hList, hIsList := hRaw.([]any)
	inList := func(list []any, name string) bool {
		for _, v := range list {
			if pyStr(v) == name {
				return true
			}
		}
		return false
	}
	names, paths := defaultLibPaths()
	out := make([]Library, 0, len(names))
	for i := range names {
		n := names[i]
		hr := true
		if hIsList {
			hr = inList(hList, n)
		}
		ep := true
		if eIsList {
			ep = inList(eList, n)
		}
		out = append(out, Library{Name: n, Source: "emby", Path: paths[i], HomeRail: hr, EmbyPage: ep})
	}
	return out
}

func (s *Server) saveLibraries(libs []Library) bool {
	err := s.cfgStore.update(func(d map[string]any) error {
		delete(d, "emby")
		delete(d, "home")
		d["libraries"] = libs
		return nil
	})
	return err == nil
}

func (s *Server) libsState() map[string]any {
	return map[string]any{"libraries": s.getLibraries()}
}

func (s *Server) embyPageLibraries() []Library {
	all := s.getLibraries()
	out := []Library{}
	for _, l := range all {
		if l.Source == "emby" && l.EmbyPage {
			out = append(out, l)
		}
	}
	return out
}

func (s *Server) embyLibsWhere(libs []Library) (string, []any) {
	pats := make([]any, 0, len(libs))
	for _, l := range libs {
		pats = append(pats, strings.TrimRight(l.Path, "/")+"/%")
	}
	if len(pats) == 0 {
		return "0", []any{}
	}
	parts := make([]string, len(pats))
	for i := range parts {
		parts[i] = "Path like ?"
	}
	return "(" + strings.Join(parts, " or ") + ")", pats
}

func (s *Server) libOfPath(p string, libs []Library) string {
	best, nm := "", ""
	for _, l := range libs {
		pre := strings.TrimRight(l.Path, "/") + "/"
		if strings.HasPrefix(p, pre) && len(pre) > len(best) {
			best, nm = pre, l.Name
		}
	}
	if nm != "" {
		return nm
	}
	return s.embyLibName(p)
}

func (s *Server) embyLibName(p string) string {
	if strings.HasPrefix(p, "/Media/115/R+18/JAV/") {
		seg := p[len("/Media/115/R+18/JAV/"):]
		if seg != "" {
			return "小姐姐" + string([]rune(seg)[0])
		}
	}
	if strings.HasPrefix(p, "/Media/115/R+18/大洋马") {
		return "洋马"
	}
	return ""
}

// ---- fs browse ----

func (s *Server) fsRoots() []map[string]any {
	names := map[string]string{"av1": "115 媒体库", "av": "CloudDrive", "av2": "磁盘 av2"}
	out := []map[string]any{}
	for _, m := range s.cfg.PathMap {
		key := strings.Trim(m.Container, "/")
		nm := names[key]
		if nm == "" {
			nm = key
		}
		host := strings.TrimRight(m.Host, "/")
		if dirExists(host) {
			out = append(out, map[string]any{"name": nm, "path": "/" + key, "host": host})
		}
	}
	if dirExists("/") {
		out = append(out, map[string]any{"name": "根目录", "path": "/", "host": "/"})
	}
	return out
}

func (s *Server) displayToHost(p string) (string, string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "/"
	}
	if p == "/" {
		return "/", "/", true
	}
	if strings.HasPrefix(p, "/vol") || strings.HasPrefix(p, "/mnt") || strings.HasPrefix(p, "/srv") {
		t := strings.TrimRight(p, "/")
		return t, t, true
	}
	if hp := s.hostPath(p + "/"); hp != "" {
		return strings.TrimRight(p, "/"), strings.TrimRight(hp, "/"), true
	}
	return "", "", false
}

func (s *Server) fsBrowse(root string) map[string]any {
	disp, host, ok := s.displayToHost(root)
	if !ok {
		return map[string]any{"error": "路径不在可浏览范围（支持 /av1、/av、/av2、宿主路径）"}
	}
	if !dirExists(host) {
		return map[string]any{"error": "目录不存在: " + disp, "path": disp}
	}
	ents, err := os.ReadDir(host)
	if err != nil {
		return map[string]any{"error": "无权限读取: " + disp, "path": disp}
	}
	entries := []map[string]any{}
	for _, e := range ents {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(host, name)); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		entries = append(entries, map[string]any{"name": name, "path": joinSlash(disp, name), "is_dir": true})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i]["name"].(string) < entries[j]["name"].(string)
	})
	count := len(entries)
	if len(entries) > 1000 {
		entries = entries[:1000]
	}
	parent := "/"
	if disp == "/" {
		parent = ""
	} else if strings.Count(disp, "/") == 1 {
		parent = "/"
	} else {
		parent = disp[:strings.LastIndex(disp, "/")]
		if parent == "" {
			parent = "/"
		}
	}
	if disp == "/av1" || disp == "/av" || disp == "/av2" {
		parent = "/"
	}
	return map[string]any{
		"path": disp, "host": host, "parent": parent, "entries": entries,
		"count": count, "roots": s.fsRoots(),
	}
}

// ---- MDC feature detection ----

func (s *Server) mdcDetect() map[string]bool {
	dbOK := false
	if db, err := s.mdcDB(); err == nil {
		var one int
		if db.QueryRow("select 1 from task limit 1").Scan(&one) == nil {
			dbOK = true
		}
	}
	apiOK := false
	if resp, err := s.httpGet(s.cfg.MdcAPI+"/api/tasks?limit=1", 1200*time.Millisecond, nil); err == nil {
		apiOK = resp.StatusCode == 200
		resp.Body.Close()
	}
	return map[string]bool{"db": dbOK, "api": apiOK, "ok": dbOK && apiOK}
}

// resolveFeatures applies the precedence env MMA_MDC > config features.mdc > auto detection.
func (s *Server) resolveFeatures() map[string]any {
	cfg := s.cfgStore.load()
	env := strings.ToLower(strings.TrimSpace(os.Getenv("MMA_MDC")))
	det := s.mdcDetect()
	var val *bool
	src := "auto"
	switch env {
	case "1", "true", "on", "yes":
		v := true
		val, src = &v, "env"
	case "0", "false", "off", "no":
		v := false
		val, src = &v, "env"
	default:
		if fm := asMap(cfg["features"]); fm != nil {
			if b, ok := fm["mdc"].(bool); ok {
				v := b
				val, src = &v, "config"
			}
		}
	}
	var reason string
	if val == nil {
		v := det["ok"]
		val = &v
		if v {
			reason = "检测到 MDCNG（db + 9207 可用）"
		} else if !det["db"] {
			reason = "未找到 mdc_ng.db"
		} else {
			reason = "MDC 后端 9207 不可达"
		}
	} else if src == "env" {
		reason = "由环境变量 MMA_MDC 指定"
	} else {
		reason = "由配置文件指定"
	}
	s.setFeatures(Features{Mdc: *val, Source: src, Detected: det, Reason: reason})
	return s.featuresInfo()
}

func (s *Server) featuresInfo() map[string]any {
	libs := s.getLibraries()
	embyDBOK := s.embyDBOk()
	mediaRoots := []map[string]any{}
	for _, d := range s.cfg.Disks {
		if dirExists(d.Host) {
			mediaRoots = append(mediaRoots, map[string]any{"name": d.Name, "path": d.Host})
		}
	}
	for _, m := range s.cfg.PathMap {
		h := strings.TrimRight(m.Host, "/")
		if dirExists(h) && !containsPath(mediaRoots, h) {
			seg := h
			if i := strings.LastIndex(h, "/"); i >= 0 && h[i+1:] != "" {
				seg = h[i+1:]
			}
			if seg == "" {
				seg = h
			}
			mediaRoots = append(mediaRoots, map[string]any{"name": seg, "path": h})
		}
	}
	f := s.featuresSnapshot()
	embyUp := false
	if embyDBOK {
		embyUp = s.embyUp()
	}
	folder, emby, local := 0, 0, 0
	for _, l := range libs {
		switch l.Source {
		case "folder":
			folder++
		case "local":
			local++
			folder++
		case "emby":
			emby++
		}
	}
	watchEnabled := false
	if c := s.ensureCatalog(); c != nil {
		watchEnabled = c.watchRunning()
	}
	cfg := s.cfgStore.load()
	return map[string]any{
		"lib_card_fields": pyStr(cfg["lib_card_fields"]),
		"version":         s.cfg.Version, "mdc": f.Mdc, "mdc_source": f.Source,
		"mdc_detected": f.Detected, "mdc_reason": f.Reason,
		"emby": embyDBOK, "emby_db": embyDBOK, "emby_url": s.cfg.EmbyURL,
		"emby_up": embyUp, "emby_db_path": s.cfg.EmbyDB,
		"config_file": s.cfg.ConfigFile, "progress_file": s.cfg.ProgressFile,
		"data_dir": s.cfg.DataDir, "libraries": len(libs),
		"libraries_folder": folder, "libraries_emby": emby, "libraries_local": local,
		"watch_enabled": watchEnabled,
		"first_run":     len(libs) == 0, "media_roots": mediaRoots,
		"path_map": s.pathMapJSON(),
	}
}

func containsPath(list []map[string]any, p string) bool {
	for _, x := range list {
		if x["path"] == p {
			return true
		}
	}
	return false
}

func (s *Server) pathMapJSON() []map[string]any {
	out := make([]map[string]any, 0, len(s.cfg.PathMap))
	for _, m := range s.cfg.PathMap {
		out = append(out, map[string]any{"container": m.Container, "host": m.Host})
	}
	return out
}

// disksInfo reports per-disk usage. statfs runs with a 2s timeout per mount
// (an unresponsive fuse mount such as a hung cloud drive must not stall
// /api/config) and the whole result is cached for 15s (3s if any disk errored).
func (s *Server) disksInfo() []map[string]any {
	s.diskMu.Lock()
	if s.diskCache != nil && time.Since(s.diskAt) < s.diskTTL {
		out := s.diskCache
		s.diskMu.Unlock()
		return out
	}
	s.diskMu.Unlock()
	type usage struct {
		total, used, free uint64
		err               error
	}
	out := []map[string]any{}
	hadErr := false
	for _, d := range s.cfg.Disks {
		if d.Name == "MDC 数据" && !s.mdcEnabled() {
			continue
		}
		ch := make(chan usage, 1)
		go func(path string) {
			t, u, f, e := diskUsage(path)
			ch <- usage{t, u, f, e}
		}(d.Host)
		var u usage
		select {
		case u = <-ch:
		case <-time.After(2 * time.Second):
			u.err = errors.New("statfs 超时（挂载点无响应）")
		}
		if u.err != nil {
			hadErr = true
			out = append(out, map[string]any{"name": d.Name, "path": d.Host, "error": u.err.Error()})
			continue
		}
		out = append(out, map[string]any{"name": d.Name, "path": d.Host, "total": u.total, "used": u.used, "free": u.free})
	}
	s.diskMu.Lock()
	s.diskCache = out
	s.diskAt = time.Now()
	if hadErr {
		s.diskTTL = 3 * time.Second
	} else {
		s.diskTTL = 15 * time.Second
	}
	s.diskMu.Unlock()
	return out
}

// disksInfoPublic strips filesystem paths for unprivileged viewers.
func (s *Server) disksInfoPublic() []map[string]any {
	out := []map[string]any{}
	for _, d := range s.disksInfo() {
		m := map[string]any{"name": d["name"]}
		for _, k := range []string{"total", "used", "free", "error"} {
			if v, ok := d[k]; ok {
				m[k] = v
			}
		}
		out = append(out, m)
	}
	return out
}

// ---- MDC config.json (sanitized) ----

var secretKeyRe = regexp.MustCompile(`(?i)(key|token|secret|password|cookie)`)

func sanitize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			if secretKeyRe.MatchString(k) {
				switch vv.(type) {
				case map[string]any, []any:
					out[k] = sanitize(vv)
				default:
					if vv == nil || vv == "" {
						out[k] = vv
					} else {
						out[k] = "***"
					}
				}
				continue
			}
			out[k] = sanitize(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = sanitize(vv)
		}
		return out
	default:
		return v
	}
}

func (s *Server) loadMdcConfigSanitized() any {
	b, err := os.ReadFile(s.cfg.MdcConfig)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return sanitize(v)
}

// httpGet is a tiny helper shared by detection code.
func (s *Server) httpGet(url string, timeout time.Duration, hdr map[string]string) (*http.Response, error) {
	return s.doRequest("GET", url, nil, hdr, timeout)
}

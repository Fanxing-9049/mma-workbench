package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Library struct {
	Name     string `json:"name" yaml:"name"`
	Source   string `json:"source" yaml:"source"`
	Path     string `json:"path" yaml:"path"`
	HomeRail bool   `json:"home_rail" yaml:"home_rail"`
	EmbyPage bool   `json:"emby_page" yaml:"emby_page"`
}

type Features struct {
	Mdc      bool            `json:"mdc"`
	Source   string          `json:"mdc_source"`
	Detected map[string]bool `json:"mdc_detected"`
	Reason   string          `json:"mdc_reason"`
}

var (
	features        = Features{Detected: map[string]bool{}}
	featMu          sync.Mutex
	configMu        sync.Mutex
	libScanMu       sync.Mutex
	libScan         = map[string]libScanEntry{}
	homeLibMu       sync.Mutex
	homeLib         = map[string]homeLibCache{}
	homeLatestCache = struct {
		sync.Mutex
		at  time.Time
		val map[string]any
	}{}
)

type libScanEntry struct {
	at    time.Time
	items []map[string]any
}

type homeLibCache struct {
	at    time.Time
	items []map[string]any
}

var defaultLibNames = func() []string {
	var out []string
	for c := 'A'; c <= 'Z'; c++ {
		out = append(out, "小姐姐"+string(c))
	}
	out = append(out, "洋马")
	return out
}()

func defaultLibPath(name string) string {
	if name == "洋马" {
		return "/Media/115/R+18/大洋马"
	}
	if strings.HasPrefix(name, "小姐姐") && len(name) == len("小姐姐")+1 {
		return "/Media/115/R+18/JAV/" + name[len("小姐姐"):]
	}
	return ""
}

func loadRawConfig() map[string]any {
	configMu.Lock()
	defer configMu.Unlock()
	if configIsYAML {
		arr := make([]any, 0, len(appCfg.Libraries))
		for _, l := range appCfg.Libraries {
			arr = append(arr, map[string]any{
				"name": l.Name, "source": l.Source, "path": l.Path,
				"home_rail": l.HomeRail, "emby_page": l.EmbyPage,
			})
		}
		return map[string]any{"libraries": arr}
	}
	return loadRawConfigUnlocked()
}

func loadRawConfigUnlocked() map[string]any {
	b, err := os.ReadFile(ConfigFile)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func saveRawConfig(cfg map[string]any) error {
	configMu.Lock()
	defer configMu.Unlock()
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(ConfigFile, b)
}

func normalizeLibPath(path, source string) string {
	if isSMBPath(path) {
		return normalizeSMBPath(path)
	}
	p := strings.TrimRight(strings.TrimSpace(path), "/")
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	if source == "emby" {
		if EmbyMediaPrefix != "" && strings.HasPrefix(p, EmbyMediaPrefix) {
			return p
		}
		if EmbyMediaHost != "" && strings.HasPrefix(p, EmbyMediaHost) {
			return EmbyMediaPrefix + p[len(EmbyMediaHost):]
		}
		if EmbyMediaHost != "" {
			if hp, ok := hostPath(p + "/"); ok && strings.HasPrefix(hp, EmbyMediaHost) {
				return EmbyMediaPrefix + strings.TrimRight(hp[len(EmbyMediaHost):], "/")
			}
		}
		return ""
	}
	return p
}

func cleanLib(x any) *Library {
	m, ok := x.(map[string]any)
	if !ok {
		return nil
	}
	name := strings.TrimSpace(str(m["name"]))
	if len(name) > 60 {
		name = name[:60]
	}
	src := strings.TrimSpace(str(m["source"]))
	if src == "" {
		src = "emby"
	}
	path := strings.TrimSpace(str(m["path"]))
	if src == "smb" {
		src = "folder"
	}
	if isSMBPath(path) {
		if src == "emby" {
			src = "folder"
		}
	} else if !strings.HasPrefix(path, "/") {
		return nil
	}
	if name == "" || (src != "emby" && src != "folder" && src != "local") {
		return nil
	}
	path = normalizeLibPath(path, src)
	if path == "" {
		return nil
	}
	homeRail := true
	if v, ok := m["home_rail"].(bool); ok {
		homeRail = v
	}
	embyPage := src == "emby"
	if v, ok := m["emby_page"].(bool); ok {
		embyPage = v
	}
	return &Library{Name: name, Source: src, Path: path, HomeRail: homeRail, EmbyPage: embyPage}
}

func getLibraries() []Library {
	configMu.Lock()
	if configIsYAML {
		out := append([]Library{}, appCfg.Libraries...)
		configMu.Unlock()
		return out
	}
	configMu.Unlock()
	cfg := loadRawConfig()
	if arr, ok := cfg["libraries"].([]any); ok {
		out := []Library{}
		seen := map[string]bool{}
		for _, x := range arr {
			c := cleanLib(x)
			if c != nil && !seen[c.Name] {
				seen[c.Name] = true
				out = append(out, *c)
			}
		}
		return out
	}
	// 兼容旧格式 emby.libs / home.rails
	if _, hasEmby := cfg["emby"]; !hasEmby {
		if _, hasHome := cfg["home"]; !hasHome {
			return []Library{}
		}
	}
	var eList, hList []string
	if e, ok := cfg["emby"].(map[string]any); ok {
		if arr, ok := e["libs"].([]any); ok {
			for _, x := range arr {
				eList = append(eList, str(x))
			}
		}
	}
	if h, ok := cfg["home"].(map[string]any); ok {
		if arr, ok := h["rails"].([]any); ok {
			for _, x := range arr {
				hList = append(hList, str(x))
			}
		}
	}
	hasE := cfg["emby"] != nil
	hasH := cfg["home"] != nil
	out := []Library{}
	for _, n := range defaultLibNames {
		hr, ep := true, true
		if hasH {
			hr = containsStr(hList, n)
		}
		if hasE {
			ep = containsStr(eList, n)
		}
		out = append(out, Library{Name: n, Source: "emby", Path: defaultLibPath(n), HomeRail: hr, EmbyPage: ep})
	}
	return out
}

func containsStr(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

func saveLibraries(libs []Library) error {
	if configIsYAML {
		configMu.Lock()
		defer configMu.Unlock()
		appCfg.Libraries = append([]Library{}, libs...)
		return saveAppConfigLocked()
	}
	cfg := loadRawConfig()
	delete(cfg, "emby")
	delete(cfg, "home")
	cfg["libraries"] = libs
	return saveRawConfig(cfg)
}

func embyPageLibraries() []Library {
	var out []Library
	for _, l := range getLibraries() {
		if l.Source == "emby" && l.EmbyPage {
			out = append(out, l)
		}
	}
	return out
}

func libOfPath(path string, libs []Library) string {
	best, nm := "", ""
	for _, l := range libs {
		pre := strings.TrimRight(l.Path, "/") + "/"
		if strings.HasPrefix(path, pre) && len(pre) > len(best) {
			best, nm = pre, l.Name
		}
	}
	if nm != "" {
		return nm
	}
	return embyLibName(path)
}

func embyLibName(path string) string {
	if strings.HasPrefix(path, "/Media/115/R+18/JAV/") {
		seg := path[len("/Media/115/R+18/JAV/"):]
		if seg != "" {
			return "小姐姐" + seg[:1]
		}
	}
	if strings.HasPrefix(path, "/Media/115/R+18/大洋马") {
		return "洋马"
	}
	return ""
}

// ---------------- features ----------------

func mdcDetect() map[string]bool {
	dbOK := false
	if f, err := mdcDB(); err == nil {
		if rows, err := queryMaps(f, "select 1 from task limit 1"); err == nil {
			dbOK = len(rows) >= 0
		}
	}
	apiOK := false
	cl := &http.Client{Timeout: 1500 * time.Millisecond}
	if resp, err := cl.Get(MDCApi + "/api/tasks?limit=1"); err == nil {
		resp.Body.Close()
		apiOK = resp.StatusCode == 200
	}
	return map[string]bool{"db": dbOK, "api": apiOK, "ok": dbOK && apiOK}
}

func resolveFeatures() Features {
	env := strings.ToLower(strings.TrimSpace(os.Getenv("MMA_MDC")))
	det := mdcDetect()
	val := false
	src := "auto"
	reason := ""
	switch env {
	case "1", "true", "on", "yes":
		val, src, reason = true, "env", "由环境变量 MMA_MDC 指定"
	case "0", "false", "off", "no":
		val, src, reason = false, "env", "由环境变量 MMA_MDC 指定"
	default:
		if b, ok := sysCfgFeatureMDC(); ok {
			val, src, reason = b, "config", "由系统配置文件指定"
		}
		if src == "auto" {
			val = det["ok"]
			if val {
				reason = "检测到 MDCNG（db + 9207 可用）"
			} else if !det["db"] {
				reason = "未找到 mdc_ng.db"
			} else {
				reason = "MDC 后端 9207 不可达"
			}
		}
	}
	f := Features{Mdc: val, Source: src, Detected: det, Reason: reason}
	featMu.Lock()
	features = f
	featMu.Unlock()
	return f
}

func featuresInfo() map[string]any {
	f := features
	libs := getLibraries()
	embyOK := embyDBOK()
	mediaRoots := []map[string]any{}
	seen := map[string]bool{}
	for _, d := range Disks {
		if dirExists(d[1]) {
			mediaRoots = append(mediaRoots, map[string]any{"name": d[0], "path": d[1]})
			seen[strings.TrimRight(d[1], "/")] = true
		}
	}
	for _, m := range PathMap {
		h := strings.TrimRight(m[1], "/")
		if dirExists(h) && !seen[h] {
			seen[h] = true
			parts := strings.Split(h, "/")
			nm := parts[len(parts)-1]
			if nm == "" {
				nm = h
			}
			mediaRoots = append(mediaRoots, map[string]any{"name": nm, "path": h})
		}
	}
	nFolder, nEmby, nLocal := 0, 0, 0
	for _, l := range libs {
		switch l.Source {
		case "emby":
			nEmby++
		case "local":
			nLocal++
			nFolder++
		default:
			nFolder++
		}
	}
	pm := []map[string]any{}
	for _, m := range PathMap {
		pm = append(pm, map[string]any{"container": m[0], "host": m[1]})
	}
	embyUp := false
	if embyOK {
		embyUp = embyIsUp()
	}
	return map[string]any{
		"version": Version, "mdc": f.Mdc, "mdc_source": f.Source, "mdc_detected": f.Detected,
		"mdc_reason": f.Reason, "emby": embyOK, "emby_db": embyOK, "emby_url": EmbyURL,
		"emby_up": embyUp, "emby_db_path": EmbyDB, "config_file": ConfigFile,
		"progress_file": ProgressFile, "data_dir": DataDir, "libraries": len(libs),
		"libraries_folder": nFolder, "libraries_emby": nEmby, "libraries_local": nLocal, "first_run": len(libs) == 0,
		"media_roots": mediaRoots, "path_map": pm,
		"lib_card_fields": libCardFieldsString(),
		"watch_enabled":   catalogWatchRunning(),
	}
}

func handleFeaturesPost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendErr(w, 405, "method not allowed")
		return
	}
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	if v, ok := req["mdc"]; ok {
		var set any
		switch x := v.(type) {
		case nil:
			set = nil
		case string:
			if x != "auto" {
				sendErr(w, 400, "bad mdc value")
				return
			}
			set = nil
		case bool:
			set = x
		default:
			sendErr(w, 400, "bad mdc value")
			return
		}
		if err := setSysCfgFeatureMDC(set); err != nil {
			sendErr(w, 500, "write system config failed")
			return
		}
	}
	resolveFeatures()
	sendJSON(w, 200, featuresInfo())
}

func handleLibsPost(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	raw, ok := req["libraries"]
	if !ok {
		sendErr(w, 400, "missing libraries")
		return
	}
	arr, ok := raw.([]any)
	if !ok {
		sendErr(w, 400, "bad libraries")
		return
	}
	out := []Library{}
	seen := map[string]bool{}
	for _, x := range arr {
		c := cleanLib(x)
		if c == nil {
			nm := ""
			src := ""
			if m, ok := x.(map[string]any); ok {
				nm = str(m["name"])
				src = str(m["source"])
			}
			hint := ""
			if src == "emby" {
				hint = "（Emby 库路径必须在 115 媒体库 /Media/115/ 下）"
			}
			sendErr(w, 400, fmt.Sprintf("无效媒体库: %s%s", nm, hint))
			return
		}
		if seen[c.Name] {
			sendErr(w, 400, "duplicate name: "+c.Name)
			return
		}
		if c.Source == "folder" && !dirExists(resolveHostPath(c.Path)) {
			sendErr(w, 400, "路径不存在: "+resolveHostPath(c.Path))
			return
		}
		seen[c.Name] = true
		out = append(out, *c)
	}
	oldLibs := map[string]Library{}
	for _, l := range getLibraries() {
		oldLibs[l.Name] = l
	}
	if err := saveLibraries(out); err != nil {
		sendErr(w, 500, "write config failed")
		return
	}
	catalogSyncLibrariesAsync()
	catalogWatchRefresh()
	for _, l := range out {
		o, ok := oldLibs[l.Name]
		if !ok || o.Path != l.Path || o.Source != l.Source {
			lib := l
			catalogEnqueueScan(lib, false, false)
		}
	}
	embyOvCache.Lock()
	embyOvCache.at = time.Time{}
	embyOvCache.Unlock()
	homeLatestCache.Lock()
	homeLatestCache.at = time.Time{}
	homeLatestCache.Unlock()
	homeLibMu.Lock()
	homeLib = map[string]homeLibCache{}
	homeLibMu.Unlock()
	libScanMu.Lock()
	libScan = map[string]libScanEntry{}
	libScanMu.Unlock()
	sendJSON(w, 200, map[string]any{"libraries": getLibraries()})
}

func handleLibsReorder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendErr(w, 405, "method not allowed")
		return
	}
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	raw, ok := req["names"]
	if !ok {
		sendErr(w, 400, "missing names")
		return
	}
	arr, ok := raw.([]any)
	if !ok {
		sendErr(w, 400, "bad names")
		return
	}
	cur := getLibraries()
	byName := map[string]Library{}
	for _, l := range cur {
		byName[l.Name] = l
	}
	if len(arr) != len(cur) {
		sendErr(w, 400, "names 必须包含全部媒体库")
		return
	}
	out := make([]Library, 0, len(cur))
	seen := map[string]bool{}
	for _, x := range arr {
		nm := str(x)
		l, ok := byName[nm]
		if !ok {
			sendErr(w, 400, "未知媒体库: "+nm)
			return
		}
		if seen[nm] {
			sendErr(w, 400, "重复媒体库: "+nm)
			return
		}
		seen[nm] = true
		out = append(out, l)
	}
	if err := saveLibraries(out); err != nil {
		sendErr(w, 500, "write config failed")
		return
	}
	sendJSON(w, 200, map[string]any{"libraries": getLibraries()})
}

// ---------------- 文件浏览 ----------------

func fsRoots() []map[string]any {
	names := map[string]string{"av1": "115 媒体库", "av": "CloudDrive", "av2": "磁盘 av2"}
	out := []map[string]any{}
	for _, m := range PathMap {
		seg := strings.Trim(m[0], "/")
		nm := names[seg]
		if nm == "" {
			nm = seg
		}
		host := strings.TrimRight(m[1], "/")
		if dirExists(host) {
			out = append(out, map[string]any{"name": nm, "path": "/" + seg, "host": host})
		}
	}
	out = append(out, map[string]any{"name": "根目录", "path": "/", "host": "/"})
	return out
}

func displayToHost(p string) (string, string) {
	p = strings.TrimSpace(p)
	if p == "" {
		p = "/"
	}
	if strings.ContainsRune(p, '\x00') {
		return "", ""
	}
	p = filepath.Clean(p)
	if p == "/" {
		return "/", "/"
	}
	if strings.HasPrefix(p, "/vol") || strings.HasPrefix(p, "/mnt") || strings.HasPrefix(p, "/srv") {
		return p, p
	}
	if hp, ok := hostPath(p + "/"); ok {
		return p, strings.TrimRight(hp, "/")
	}
	return "", ""
}

func fsBrowse(root string) map[string]any {
	disp, host := displayToHost(root)
	if host == "" {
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
		if strings.HasPrefix(e.Name(), ".") || !e.IsDir() {
			continue
		}
		p := "/" + e.Name()
		if disp != "/" {
			p = strings.TrimRight(disp, "/") + "/" + e.Name()
		}
		entries = append(entries, map[string]any{"name": e.Name(), "path": p, "is_dir": true})
	}
	sort.Slice(entries, func(i, j int) bool { return str(entries[i]["name"]) < str(entries[j]["name"]) })
	parent := ""
	if disp != "/" {
		if strings.Count(disp, "/") == 1 {
			parent = "/"
		} else {
			parent = disp[:strings.LastIndex(disp, "/")]
			if parent == "" {
				parent = "/"
			}
		}
	}
	if disp == "/av1" || disp == "/av" || disp == "/av2" {
		parent = "/"
	}
	if len(entries) > 1000 {
		entries = entries[:1000]
	}
	return map[string]any{"path": disp, "host": host, "parent": parent, "entries": entries, "count": len(entries), "roots": fsRoots()}
}

func sanitizeObj(obj any, key string) any {
	switch x := obj.(type) {
	case map[string]any:
		out := map[string]any{}
		lowKey := strings.ToLower(key)
		for k, v := range x {
			if regexpMust(`(?i)(key|token|secret|pass|cookie)`).MatchString(k) {
				if _, isMap := v.(map[string]any); !isMap {
					if _, isArr := v.([]any); !isArr {
						if v != nil && v != "" {
							out[k] = "***"
						} else {
							out[k] = v
						}
						continue
					}
				}
			}
			out[k] = sanitizeObj(v, k)
		}
		_ = lowKey
		return out
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = sanitizeObj(v, key)
		}
		return out
	}
	return obj
}

func regexpMust(p string) *regexp.Regexp {
	return regexp.MustCompile(p)
}

func loadMdcConfig() any {
	b, err := os.ReadFile(ConfigJSON)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var d any
	if err := json.Unmarshal(b, &d); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return sanitizeObj(d, "")
}

func disksInfo() []map[string]any {
	out := []map[string]any{}
	for _, d := range Disks {
		if d[0] == "MDC 数据" && !features.Mdc {
			continue
		}
		var st os.FileInfo
		_ = st
		total, used, free, err := diskUsage(d[1])
		if err != nil {
			out = append(out, map[string]any{"name": d[0], "path": d[1], "error": err.Error()})
			continue
		}
		out = append(out, map[string]any{"name": d[0], "path": d[1], "total": total, "used": used, "free": free})
	}
	return out
}

func handleConfig(w http.ResponseWriter, r *http.Request) {
	pm := []map[string]any{}
	for _, m := range PathMap {
		pm = append(pm, map[string]any{"container": m[0], "host": m[1]})
	}
	if !features.Mdc {
		sendJSON(w, 200, map[string]any{"config": map[string]any{}, "disks": disksInfo(), "db": nil, "path_map": pm, "mdc": false})
		return
	}
	dbs := map[string]any{}
	if n, ok := taskTotalCached("all", "all", ""); ok {
		dbs["task"] = n
	} else if rows, err := queryMaps(DBFile, "select count(*) as n from task"); err == nil && len(rows) > 0 {
		dbs["task"] = intval(rows[0]["n"])
	}
	for _, t := range []string{"log", "actress_profile", "manual_job", "wash_record"} {
		if rows, err := queryMaps(DBFile, "select count(*) as n from "+t); err == nil && len(rows) > 0 {
			dbs[t] = intval(rows[0]["n"])
		}
	}
	var size int64
	for _, suf := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(DBFile + suf); err == nil {
			size += st.Size()
		}
	}
	sendJSON(w, 200, map[string]any{"config": loadMdcConfig(), "disks": disksInfo(), "db": map[string]any{"size": size, "counts": dbs}, "path_map": pm})
}

var _ = filepath.Join

package server

import (
	"mma/internal/store"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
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
	m := store.AsMap(x)
	if m == nil {
		return Library{}, false
	}
	name := strings.TrimSpace(store.PyStr(orEmpty(m["name"])))
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	src := strings.TrimSpace(store.PyStr(orEmpty(m["source"])))
	if src == "" {
		src = "emby"
	}
	rawPath := strings.TrimSpace(store.PyStr(orEmpty(m["path"])))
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
	eRaw := store.AsMap(cfg["emby"])["libs"]
	hRaw := store.AsMap(cfg["home"])["rails"]
	eList, eIsList := eRaw.([]any)
	hList, hIsList := hRaw.([]any)
	inList := func(list []any, name string) bool {
		for _, v := range list {
			if store.PyStr(v) == name {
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
		if store.DirExists(host) {
			out = append(out, map[string]any{"name": nm, "path": "/" + key, "host": host})
		}
	}
	if store.DirExists("/") {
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
	if !store.DirExists(host) {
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
		entries = append(entries, map[string]any{"name": name, "path": store.JoinSlash(disp, name), "is_dir": true})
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

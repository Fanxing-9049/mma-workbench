package libcfg

import (
	"mma/internal/config"
	"mma/internal/store"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Service resolves configured paths and library lists.
type Service struct {
	cfg   func() config.Config
	store *config.Store
}

// NewService builds a Service over the live config and its persistent store.
func NewService(cfg func() config.Config, store *config.Store) *Service {
	return &Service{cfg: cfg, store: store}
}

func pyStr(v any) string {
	if !store.PyTruthy(v) {
		return ""
	}
	return store.PyStr(v)
}

// ---- path mapping ----

// hostPath maps a container/display path prefix to its host path.
// The input is cleaned first so ".." segments cannot escape a mapped root
// (fixes the /img?p= traversal of the Python version).
func (s *Service) HostPath(p string) string {
	h, _, ok := s.HostPathRoot(p)
	if !ok {
		return ""
	}
	return h
}

// ContainerPath maps a host path back to the matching container/display prefix.
// It is the inverse of HostPath and returns "" when no path_map entry matches.
func (s *Service) ContainerPath(host string) string {
	hp := strings.TrimSpace(strings.ReplaceAll(host, "\\", "/"))
	if hp == "" {
		return ""
	}
	bestC, bestH := "", ""
	for _, m := range s.cfg().PathMap {
		if strings.TrimSpace(m.Host) == "" || m.Container == "" {
			continue
		}
		h := m.Host
		if !strings.HasSuffix(h, "/") {
			h += "/"
		}
		if !strings.HasPrefix(hp, h) {
			continue
		}
		if len(h) > len(bestH) {
			bestH, bestC = h, m.Container
		}
	}
	if bestC == "" {
		return ""
	}
	if !strings.HasSuffix(bestC, "/") {
		bestC += "/"
	}
	return bestC + strings.TrimPrefix(hp, bestH)
}

// hostPathRoot returns the mapped host path and the matched host root prefix.
func (s *Service) HostPathRoot(p string) (string, string, bool) {
	if p == "" {
		return "", "", false
	}
	trailing := strings.HasSuffix(p, "/")
	cp := path.Clean("/" + strings.TrimPrefix(p, "/"))
	if trailing && cp != "/" {
		cp += "/"
	}
	for _, m := range s.cfg().PathMap {
		if strings.TrimSpace(m.Host) == "" || m.Container == "" {
			continue
		}
		if strings.HasPrefix(cp, m.Container) {
			return m.Host + strings.TrimPrefix(cp, m.Container), m.Host, true
		}
	}
	return "", "", false
}

func (s *Service) EmbyHost(p string) string {
	if strings.HasPrefix(p, s.cfg().EmbyMediaPrefix) {
		return s.cfg().EmbyMediaHost + p[len(s.cfg().EmbyMediaPrefix):]
	}
	return p
}

func (s *Service) ResolveHostPath(p string) string {
	if strings.HasPrefix(p, "/Media/") {
		return s.EmbyHost(p)
	}
	if hp := s.HostPath(p); hp != "" {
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

func (s *Service) DefaultLibraries() []config.Library {
	names, paths := defaultLibPaths()
	out := make([]config.Library, 0, len(names))
	for i := range names {
		out = append(out, config.Library{Name: names[i], Source: "emby", Path: paths[i], HomeRail: true, EmbyPage: true})
	}
	return out
}

func (s *Service) NormalizeLibPath(p, source string) (string, bool) {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		return "", false
	}
	if source == "emby" {
		if strings.HasPrefix(p, s.cfg().EmbyMediaPrefix) {
			return p, true
		}
		if strings.HasPrefix(p, s.cfg().EmbyMediaHost) {
			return s.cfg().EmbyMediaPrefix + p[len(s.cfg().EmbyMediaHost):], true
		}
		var hp string
		if p != "/" {
			hp = s.HostPath(p + "/")
		}
		if hp != "" && strings.HasPrefix(hp, s.cfg().EmbyMediaHost) {
			return s.cfg().EmbyMediaPrefix + strings.TrimRight(hp[len(s.cfg().EmbyMediaHost):], "/"), true
		}
		return "", false
	}
	return p, true
}

func (s *Service) CleanLib(x any) (config.Library, bool) {
	m := store.AsMap(x)
	if m == nil {
		return config.Library{}, false
	}
	name := strings.TrimSpace(store.PyStr(pyStr(m["name"])))
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	src := strings.TrimSpace(store.PyStr(pyStr(m["source"])))
	if src == "" {
		src = "emby"
	}
	rawPath := strings.TrimSpace(store.PyStr(pyStr(m["path"])))
	if name == "" || (src != "emby" && src != "folder" && src != "local") || !strings.HasPrefix(rawPath, "/") {
		return config.Library{}, false
	}
	np, ok := s.NormalizeLibPath(rawPath, src)
	if !ok {
		return config.Library{}, false
	}
	homeRail := true
	if v, exists := m["home_rail"]; exists {
		homeRail = store.PyTruthy(v)
	}
	embyPage := src == "emby"
	if v, exists := m["emby_page"]; exists {
		embyPage = store.PyTruthy(v)
	}
	return config.Library{Name: name, Source: src, Path: np, HomeRail: homeRail, EmbyPage: embyPage}, true
}

// ParseLibraries validates the raw "libraries" array from POST /api/libs.
// It returns the cleaned list or a user-facing error message.
func (s *Service) ParseLibraries(raw any) ([]config.Library, string) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, "bad libraries"
	}
	out := []config.Library{}
	seen := map[string]bool{}
	for _, x := range arr {
		c, ok := s.CleanLib(x)
		if !ok {
			nm, src := "", ""
			if m := store.AsMap(x); m != nil {
				nm, src = store.PyStr(m["name"]), store.PyStr(m["source"])
			} else {
				nm = store.PyStr(x)
			}
			hint := ""
			if src == "emby" {
				hint = "（Emby 库路径必须在 115 媒体库 /Media/115/ 下）"
			}
			return nil, "无效媒体库: " + nm + hint
		}
		if seen[c.Name] {
			return nil, "duplicate name: " + c.Name
		}
		if c.Source != "emby" {
			rp := s.ResolveHostPath(c.Path)
			if !store.DirExists(rp) {
				return nil, "路径不存在: " + rp
			}
		}
		seen[c.Name] = true
		out = append(out, c)
	}
	return out, ""
}

func (s *Service) GetLibraries() []config.Library {
	cfg := s.store.Load()
	if raw, ok := cfg["libraries"]; ok && raw != nil {
		if arr, isList := raw.([]any); isList {
			out := []config.Library{}
			seen := map[string]bool{}
			for _, x := range arr {
				if c, ok := s.CleanLib(x); ok && !seen[c.Name] {
					seen[c.Name] = true
					out = append(out, c)
				}
			}
			return out
		}
	}
	if !store.PyTruthy(cfg["emby"]) && !store.PyTruthy(cfg["home"]) {
		return []config.Library{}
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
	out := make([]config.Library, 0, len(names))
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
		out = append(out, config.Library{Name: n, Source: "emby", Path: paths[i], HomeRail: hr, EmbyPage: ep})
	}
	return out
}

func (s *Service) SaveLibraries(libs []config.Library) bool {
	err := s.store.Update(func(d map[string]any) error {
		delete(d, "emby")
		delete(d, "home")
		d["libraries"] = libs
		return nil
	})
	return err == nil
}

func (s *Service) LibsState() map[string]any {
	return map[string]any{"libraries": s.GetLibraries()}
}

func (s *Service) EmbyPageLibraries() []config.Library {
	all := s.GetLibraries()
	out := []config.Library{}
	for _, l := range all {
		if l.Source == "emby" && l.EmbyPage {
			out = append(out, l)
		}
	}
	return out
}

func (s *Service) EmbyLibsWhere(libs []config.Library) (string, []any) {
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

// BuildItemsWhere builds the Emby Items SQL predicate and args: type=5, the
// emby-page library Path filter, the chosen filter predicate, an optional lib
// prefix and an optional sanitized name/path LIKE term. badLib is true when
// lib is not one of elibs.
func (s *Service) BuildItemsWhere(elibs []config.Library, lib, filterSQL, term string) (where string, args []any, badLib bool) {
	lw, lwa := s.EmbyLibsWhere(elibs)
	parts := []string{"type=5", lw, filterSQL}
	args = append([]any{}, lwa...)
	if lib != "" {
		var hitLib *config.Library
		for i := range elibs {
			if elibs[i].Name == lib {
				hitLib = &elibs[i]
				break
			}
		}
		if hitLib == nil {
			return "", nil, true
		}
		parts = append(parts, "Path like ?")
		args = append(args, strings.TrimRight(hitLib.Path, "/")+"/%")
	}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		parts = append(parts, "(Name like ? or Path like ?)")
		args = append(args, like, like)
	}
	return strings.Join(parts, " and "), args, false
}

func (s *Service) LibOfPath(p string, libs []config.Library) string {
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
	return s.EmbyLibName(p)
}

func (s *Service) EmbyLibName(p string) string {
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

func (s *Service) FsRoots() []map[string]any {
	names := map[string]string{"av1": "115 媒体库", "av": "CloudDrive", "av2": "磁盘 av2"}
	out := []map[string]any{}
	for _, m := range s.cfg().PathMap {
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

func (s *Service) DisplayToHost(p string) (string, string, bool) {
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
	if hp := s.HostPath(p + "/"); hp != "" {
		return strings.TrimRight(p, "/"), strings.TrimRight(hp, "/"), true
	}
	return "", "", false
}

func (s *Service) FsBrowse(root string) map[string]any {
	disp, host, ok := s.DisplayToHost(root)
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
		"count": count, "roots": s.FsRoots(),
	}
}

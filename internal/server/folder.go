package server

import (
	"bufio"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FolderItem is one entry of a folder-based media library.
type FolderItem struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Lib         string  `json:"lib"`
	Folder      string  `json:"folder"`
	Path        string  `json:"path"`
	Rel         string  `json:"rel"`
	Mtime       float64 `json:"mtime"`
	HasPoster   bool    `json:"has_poster"`
	HasOverview bool    `json:"has_overview"`
	Plot        string  `json:"plot"`
	Poster      string  `json:"poster"`
}

type scanEntry struct {
	at    time.Time
	items []FolderItem
}

// scanFolderLibrary mirrors scan_folder_library(lib, limit).
// Returns the full response map (items truncated to limit).
func (s *Server) scanFolderLibrary(lib Library, limit int) map[string]any {
	if limit == 0 {
		limit = 18
	}
	limit = clampInt(limit, 4, 30)
	rawRoot := s.resolveHostPath(lib.Path)
	if rawRoot == "" || !dirExists(rawRoot) {
		return map[string]any{"items": []FolderItem{}, "lib": lib.Name, "ts": nowUnix(),
			"sid": "", "error": "路径不存在: " + rawRoot}
	}
	root := strings.TrimRight(rawRoot, "/")
	if root == "" {
		root = "/"
	}
	hit := s.scanC.Get(root)
	var items []FolderItem
	if hit != nil && time.Since(hit.at) < 60*time.Second {
		items = hit.items
	} else {
		items = []FolderItem{}
		baseDepth := strings.Count(filepath.ToSlash(root), "/")
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				return nil
			}
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			depth := strings.Count(filepath.ToSlash(p), "/") - baseDepth
			if depth > 4 {
				return filepath.SkipDir
			}
			ents, err := os.ReadDir(p)
			if err != nil {
				return filepath.SkipDir
			}
			var names, vids []string
			for _, e := range ents {
				if e.IsDir() {
					continue
				}
				names = append(names, e.Name())
				if hasVideoExt(e.Name()) {
					vids = append(vids, e.Name())
				}
			}
			if len(vids) == 0 {
				return nil
			}
			sort.Slice(vids, func(i, j int) bool {
				si := strings.HasSuffix(strings.ToLower(vids[i]), ".strm")
				sj := strings.HasSuffix(strings.ToLower(vids[j]), ".strm")
				if si != sj {
					return !si
				}
				return strings.ToLower(vids[i]) < strings.ToLower(vids[j])
			})
			title, plot := nfoInfo(p, names)
			poster := findPoster(p, names)
			var mt float64
			if st, err := os.Stat(filepath.Join(p, vids[0])); err == nil {
				mt = float64(st.ModTime().UnixNano()) / 1e9
			}
			rel, _ := filepath.Rel(root, p)
			nm := title
			if nm == "" {
				if rel != "." {
					nm = filepath.Base(p)
				} else {
					nm = filepath.Base(root)
				}
			}
			it := FolderItem{
				ID: "", Name: nm, Lib: lib.Name, Folder: p, Path: filepath.Join(p, vids[0]),
				Rel: rel, Mtime: mt, HasPoster: poster != "", HasOverview: plot != "", Plot: plot,
			}
			if poster != "" {
				it.Poster = "/api/lib/poster?lib=" + pyQuote(lib.Name, "") + "&d=" + pyQuote(rel, "")
			}
			items = append(items, it)
			if len(items) >= 2000 {
				return fs.SkipAll
			}
			return filepath.SkipDir
		})
		sort.SliceStable(items, func(i, j int) bool { return items[i].Mtime > items[j].Mtime })
		s.scanC.Put(root, &scanEntry{at: time.Now(), items: items})
	}
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []FolderItem{}
	}
	return map[string]any{"items": out, "lib": lib.Name, "ts": nowUnix(), "sid": ""}
}

func (s *Server) folderLibByName(name string) (Library, bool) {
	for _, l := range s.getLibraries() {
		if l.Name == name {
			return l, true
		}
	}
	return Library{}, false
}

func (s *Server) clearLibScan() {
	s.scanC.Clear()
}

// folderLibraryItems mirrors folder_library_items(libname, page, size).
func (s *Server) folderLibraryItems(libname string, page, size int) (map[string]any, bool) {
	lib, ok := s.folderLibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil, false
	}
	s.scanFolderLibrary(lib, 30)
	root := s.resolveHostPath(lib.Path)
	if root == "" {
		return map[string]any{"total": 0, "page": 1, "size": size, "items": []FolderItem{}}, true
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	hit := s.scanC.Get(root)
	var items []FolderItem
	if hit != nil {
		items = hit.items
	}
	size = clampInt(size, 1, 60)
	if page < 1 {
		page = 1
	}
	lo := (page - 1) * size
	if lo > len(items) {
		lo = len(items)
	}
	hi := lo + size
	if hi > len(items) {
		hi = len(items)
	}
	pageItems := append([]FolderItem{}, items[lo:hi]...)
	return map[string]any{"total": len(items), "page": page, "size": size, "items": pageItems}, true
}

// folderLibLookup mirrors _folder_lib_lookup.
func (s *Server) folderLibLookup(libname, rel string) (*Library, string, []FolderItem, int, *FolderItem, bool) {
	lib, ok := s.folderLibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil, "", nil, 0, nil, false
	}
	s.scanFolderLibrary(lib, 30)
	root := s.resolveHostPath(lib.Path)
	if root == "" {
		return nil, "", nil, 0, nil, false
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	hit := s.scanC.Get(root)
	var items []FolderItem
	if hit != nil {
		items = hit.items
	}
	for i := range items {
		if items[i].Rel == rel {
			return &lib, root, items, i, &items[i], true
		}
	}
	return nil, "", nil, 0, nil, false
}

// folderItemVersions mirrors folder_item_versions(it).
func (s *Server) folderItemVersions(it *FolderItem) []map[string]any {
	folder := it.Folder
	cur := pyBasename(it.Path)
	out := []map[string]any{}
	ents, err := os.ReadDir(folder)
	if err != nil {
		ents = nil
	}
	for _, e := range ents {
		f := e.Name()
		if !hasVideoExt(f) {
			continue
		}
		hp := filepath.Join(folder, f)
		if !fileExists(hp) {
			continue
		}
		lab := verLabel(f, 0, 0)
		kind := "local"
		if strings.HasSuffix(strings.ToLower(f), ".strm") {
			kind = "strm"
		}
		var size int64
		if kind == "local" {
			size = fileSize(hp)
		}
		rec := map[string]any{
			"id": "", "file": f, "label": lab, "kind": kind, "size": size,
			"width": 0, "height": 0, "current": f == cur, "path": hp,
		}
		replaced := false
		for i, ex := range out {
			if ex["label"] == lab {
				if ex["kind"] == "strm" && kind != "strm" {
					out[i] = rec
				}
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, rec)
		}
	}
	if len(out) > 0 {
		anyCur := false
		for _, v := range out {
			if v["current"].(bool) {
				anyCur = true
				break
			}
		}
		if !anyCur {
			out[0]["current"] = true
		}
	}
	return out
}

// folderPlay mirrors folder_play(libname, rel, ver_file).
func (s *Server) folderPlay(libname, rel, verFile string) (map[string]any, error) {
	_, _, items, idx, it, ok := s.folderLibLookup(libname, rel)
	if !ok {
		return nil, errStr("未找到该条目")
	}
	folder := it.Folder
	hp := it.Path
	if verFile != "" {
		cand := filepath.Join(folder, pyBasename(verFile))
		if fileExists(cand) {
			hp = cand
		}
	}
	if hp == "" || !fileExists(hp) {
		return nil, errStr("文件不存在: " + hp)
	}
	src := s.srcForHostfile(hp)
	if src == "" {
		return nil, errStr("没有可播放的源")
	}
	proxySrc := ""
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		proxySrc = src
		src = "/api/lib/stream?lib=" + pyQuote(libname, "") + "&rel=" + pyQuote(rel, "")
		if verFile != "" {
			src += "&ver=" + pyQuote(verFile, "")
		}
	}
	key := "f:" + libname + ":" + rel
	pos := s.prog.get(key, pyBasename(hp))
	limit := len(items)
	if limit > 300 {
		limit = 300
	}
	playlist := make([]map[string]any, 0, limit)
	for _, x := range items[:limit] {
		playlist = append(playlist, map[string]any{
			"id":   "f:" + pyQuote(libname, "") + ":" + pyQuote(x.Rel, ""),
			"rel":  x.Rel,
			"name": x.Name,
			"lib":  libname,
		})
	}
	curID := "f:" + pyQuote(libname, "") + ":" + pyQuote(rel, "")
	container := strings.TrimPrefix(strings.ToLower(filepath.Ext(hp)), ".")
	name := it.Name
	if name == "" {
		name = pyBasename(folder)
	}
	return map[string]any{
		"ok": true, "id": curID, "kind": "folder", "lib": libname, "rel": rel,
		"name": name, "src": src, "codec": "", "acodec": "", "width": 0, "height": 0,
		"container": container, "duration_ticks": 0, "position_ticks": pos,
		"file": pyBasename(hp), "versions": s.folderItemVersions(it), "offline": true,
		"playlist": playlist, "index": idx, "proxy_src": proxySrc,
	}, nil
}

// folderDetail mirrors folder_detail(libname, rel).
func (s *Server) folderDetail(libname, rel string) map[string]any {
	lib, _, _, _, it, ok := s.folderLibLookup(libname, rel)
	if !ok {
		return map[string]any{"error": "not found"}
	}
	_ = lib
	folder := it.Folder
	nfo := nfoFull(folder)
	var names []string
	if ents, err := os.ReadDir(folder); err == nil {
		for _, e := range ents {
			names = append(names, e.Name())
		}
	}
	poster := findPoster(folder, names)
	backdrop := findArt(folder, []string{"fanart", "backdrop", "thumb"})
	if backdrop == "" {
		backdrop = poster
	}
	size := fileSize(it.Path)
	q := func(p string) string { return "/api/lib/file?p=" + pyQuote(p, "") }
	plot := orEmpty(nfo["plot"])
	if plot == "" {
		plot = orEmpty(nfo["outline"])
	}
	if plot == "" {
		plot = it.Plot
	}
	plot = cleanPlot(plot)
	name := orEmpty(nfo["title"])
	if name == "" {
		name = it.Name
	}
	year := orEmpty(nfo["year"])
	premiere := orEmpty(nfo["premiered"])
	studio := orEmpty(nfo["studio"])
	runtime := orEmpty(nfo["runtime"])
	num := orEmpty(nfo["num"])
	tags, genres, actors := nfoList(nfo, "tags"), nfoList(nfo, "genres"), nfoList(nfo, "actors")
	posterURL, backdropURL := "", ""
	if poster != "" {
		posterURL = q(poster)
	}
	if backdrop != "" {
		backdropURL = q(backdrop)
	}
	return map[string]any{
		"id":   "f:" + pyQuote(libname, "") + ":" + pyQuote(rel, ""),
		"kind": "folder", "lib": libname, "rel": rel, "name": name,
		"plot": plot, "year": year, "premiere": premiere,
		"studio": studio, "runtime": runtime, "num": num,
		"tags": tags, "genres": genres, "actors": actors,
		"path": it.Path, "folder": folder, "poster": posterURL, "backdrop": backdropURL,
		"has_nfo": len(nfo) > 0, "width": 0, "height": 0, "size": size,
		"versions": s.folderItemVersions(it),
	}
}

func nfoList(nfo map[string]any, key string) []string {
	if v, ok := nfo[key].([]string); ok && v != nil {
		return v
	}
	return []string{}
}

// folderFileBytes mirrors folder_file_bytes: only images inside the library root.
func (s *Server) folderFileBytes(libname, rel, p string) []byte {
	lib, ok := s.folderLibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil
	}
	root := s.resolveHostPath(lib.Path)
	if root == "" || !dirExists(root) {
		return nil
	}
	rootReal := realPath(root)
	rp := realPath(p)
	if !isWithin(rootReal, rp) || !fileExists(rp) {
		return nil
	}
	low := strings.ToLower(rp)
	if !(strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".webp")) {
		return nil
	}
	b, err := os.ReadFile(rp)
	if err != nil {
		return nil
	}
	return b
}

// libPosterBytes mirrors lib_poster_bytes.
func (s *Server) libPosterBytes(libname, rel string) []byte {
	lib, ok := s.folderLibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil
	}
	root := s.resolveHostPath(lib.Path)
	if root == "" || !dirExists(root) {
		return nil
	}
	rootReal := realPath(root)
	relOrDot := rel
	if relOrDot == "" {
		relOrDot = "."
	}
	d := realPath(filepath.Join(root, relOrDot))
	if !isWithin(rootReal, d) {
		return nil
	}
	ents, err := os.ReadDir(d)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	p := findPoster(d, names)
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	return b
}

// srcForHostfile mirrors _src_for_hostfile.
func (s *Server) srcForHostfile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		if u := readStrm(hp); u != "" {
			return "/api/emby/media?u=" + pyQuote(u, "")
		}
		return ""
	}
	return "/api/local/stream?p=" + pyQuote(hp, "")
}

// directSrcForHostfile returns the raw upstream URL for .strm entries so the
// browser can fetch it directly (ps2115 / strm302 handles UA/proxy itself).
// Local files keep using the MMA stream endpoint.
func (s *Server) directSrcForHostfile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		if u := readStrm(hp); u != "" {
			return u
		}
		return ""
	}
	return s.srcForHostfile(hp)
}

// handleLibStream resolves a folder-library entry and redirects the browser to
// the direct .strm URL (or the legacy proxy endpoint when proxy=1).
func (s *Server) handleLibStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	libname, rel, verFile := q.Get("lib"), q.Get("rel"), q.Get("ver")
	if s.denyLibraryAccess(w, r, libname, true) {
		return
	}
	_, _, _, _, it, ok := s.folderLibLookup(libname, rel)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	hp := it.Path
	if verFile != "" {
		cand := filepath.Join(it.Folder, pyBasename(verFile))
		if fileExists(cand) {
			hp = cand
		}
	}
	if hp == "" || !fileExists(hp) {
		writeErr(w, 404, "file not found")
		return
	}
	var loc string
	if q.Get("proxy") == "1" || !directUAOK(r.UserAgent()) {
		loc = s.srcForHostfile(hp)
	} else {
		loc = s.directSrcForHostfile(hp)
	}
	if loc == "" {
		writeErr(w, 404, "no source")
		return
	}
	http.Redirect(w, r, loc, http.StatusFound)
}

// readStrm returns the first http(s) URL line in a .strm file.
func readStrm(hp string) string {
	f, err := os.Open(hp)
	if err != nil {
		return ""
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			return line
		}
		if err != nil {
			return ""
		}
	}
}

// allowedMediaFile mirrors _allowed_media_file.
func (s *Server) allowedMediaFile(hp string) bool {
	rp := realPath(hp)
	roots := make([]string, 0, 8)
	// Only trust roots that are actually configured. An empty EmbyMediaHost
	// resolves to the process working directory (and an empty resolved root
	// used to fall back to "/"), which would expose arbitrary local files.
	if v := strings.TrimSpace(s.cfg.EmbyMediaHost); v != "" {
		if r := realPath(v); r != "" {
			roots = append(roots, r)
		}
	}
	for _, l := range s.getLibraries() {
		if l.Source != "emby" {
			if r := s.resolveHostPath(l.Path); r != "" {
				roots = append(roots, realPath(r))
			}
		}
	}
	for _, r := range roots {
		r = strings.TrimRight(r, "/")
		if r == "" {
			continue
		}
		if isWithin(r, rp) {
			return true
		}
	}
	return false
}

func nowUnix() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

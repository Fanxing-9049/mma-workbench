package folder

import (
	"bufio"
	"io/fs"
	"mma/internal/config"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Deps wires the folder domain to the server state it needs.
type Deps struct {
	Libraries       func() []config.Library
	ResolveHostPath func(string) string
	Progress        func(key, ver string) int64
	EmbyMediaHost   func() string
}

// Service implements folder-library scanning, lookup and playback metadata.
type Service struct {
	deps Deps
	scan *ScanCache
}

// NewService builds a Service with its own scan cache.
func NewService(d Deps) *Service {
	return &Service{deps: d, scan: &ScanCache{}}
}

// ScanCache owns the folder-library scan entries keyed by root path.
type ScanCache struct {
	mu sync.Mutex
	m  map[string]*ScanEntry
}

// Get returns the cached scan entry for root (nil when absent).
func (c *ScanCache) Get(root string) *ScanEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[root]
}

// Put stores a scan entry.
func (c *ScanCache) Put(root string, e *ScanEntry) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]*ScanEntry{}
	}
	c.m[root] = e
	c.mu.Unlock()
}

// Clear drops all scan entries.
func (c *ScanCache) Clear() {
	c.mu.Lock()
	c.m = map[string]*ScanEntry{}
	c.mu.Unlock()
}

// ForEach visits every cached scan entry under the lock.
func (c *ScanCache) ForEach(fn func(e *ScanEntry)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.m {
		fn(e)
	}
}

// Item is one entry of a folder-based media library.
type Item struct {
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

// ScanEntry is a cached folder-library scan.
type ScanEntry struct {
	At    time.Time
	Items []Item
}

// scanFolderLibrary mirrors scan_folder_library(lib, limit).
// Returns the full response map (items truncated to limit).
func (s *Service) ScanLibrary(lib config.Library, limit int) map[string]any {
	if limit == 0 {
		limit = 18
	}
	limit = store.ClampInt(limit, 4, 30)
	rawRoot := s.deps.ResolveHostPath(lib.Path)
	if rawRoot == "" || !store.DirExists(rawRoot) {
		return map[string]any{"items": []Item{}, "lib": lib.Name, "ts": nowUnix(),
			"sid": "", "error": "路径不存在: " + rawRoot}
	}
	root := strings.TrimRight(rawRoot, "/")
	if root == "" {
		root = "/"
	}
	hit := s.scan.Get(root)
	var items []Item
	if hit != nil && time.Since(hit.At) < 60*time.Second {
		items = hit.Items
	} else {
		items = []Item{}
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
				if nfopkg.HasVideoExt(e.Name()) {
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
			title, plot := nfopkg.NfoInfo(p, names)
			poster := nfopkg.FindPoster(p, names)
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
			it := Item{
				ID: "", Name: nm, Lib: lib.Name, Folder: p, Path: filepath.Join(p, vids[0]),
				Rel: rel, Mtime: mt, HasPoster: poster != "", HasOverview: plot != "", Plot: plot,
			}
			if poster != "" {
				it.Poster = "/api/lib/poster?lib=" + store.PyQuote(lib.Name, "") + "&d=" + store.PyQuote(rel, "")
			}
			items = append(items, it)
			if len(items) >= 2000 {
				return fs.SkipAll
			}
			return filepath.SkipDir
		})
		sort.SliceStable(items, func(i, j int) bool { return items[i].Mtime > items[j].Mtime })
		s.scan.Put(root, &ScanEntry{At: time.Now(), Items: items})
	}
	out := items
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []Item{}
	}
	return map[string]any{"items": out, "lib": lib.Name, "ts": nowUnix(), "sid": ""}
}

func (s *Service) LibByName(name string) (config.Library, bool) {
	for _, l := range s.deps.Libraries() {
		if l.Name == name {
			return l, true
		}
	}
	return config.Library{}, false
}

func (s *Service) ClearScan() {
	s.scan.Clear()
}

func (s *Service) LibraryItems(libname string, page, size int) (map[string]any, bool) {
	lib, ok := s.LibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil, false
	}
	s.ScanLibrary(lib, 30)
	root := s.deps.ResolveHostPath(lib.Path)
	if root == "" {
		return map[string]any{"total": 0, "page": 1, "size": size, "items": []Item{}}, true
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	hit := s.scan.Get(root)
	var items []Item
	if hit != nil {
		items = hit.Items
	}
	size = store.ClampInt(size, 1, 60)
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
	pageItems := append([]Item{}, items[lo:hi]...)
	return map[string]any{"total": len(items), "page": page, "size": size, "items": pageItems}, true
}

// folderLibLookup mirrors _folder_lib_lookup.
func (s *Service) LibLookup(libname, rel string) (*config.Library, string, []Item, int, *Item, bool) {
	lib, ok := s.LibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil, "", nil, 0, nil, false
	}
	s.ScanLibrary(lib, 30)
	root := s.deps.ResolveHostPath(lib.Path)
	if root == "" {
		return nil, "", nil, 0, nil, false
	}
	root = strings.TrimRight(root, "/")
	if root == "" {
		root = "/"
	}
	hit := s.scan.Get(root)
	var items []Item
	if hit != nil {
		items = hit.Items
	}
	for i := range items {
		if items[i].Rel == rel {
			return &lib, root, items, i, &items[i], true
		}
	}
	return nil, "", nil, 0, nil, false
}

// folderItemVersions mirrors folder_item_versions(it).
func (s *Service) ItemVersions(it *Item) []map[string]any {
	folder := it.Folder
	cur := filepath.Base(it.Path)
	out := []map[string]any{}
	ents, err := os.ReadDir(folder)
	if err != nil {
		ents = nil
	}
	for _, e := range ents {
		f := e.Name()
		if !nfopkg.HasVideoExt(f) {
			continue
		}
		hp := filepath.Join(folder, f)
		if !store.FileExists(hp) {
			continue
		}
		lab := nfopkg.VerLabel(f, 0, 0)
		kind := "local"
		if strings.HasSuffix(strings.ToLower(f), ".strm") {
			kind = "strm"
		}
		var size int64
		if kind == "local" {
			size = store.FileSize(hp)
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

func (s *Service) Play(libname, rel, verFile string) (map[string]any, error) {
	_, _, items, idx, it, ok := s.LibLookup(libname, rel)
	if !ok {
		return nil, store.ErrStr("未找到该条目")
	}
	folder := it.Folder
	hp := it.Path
	if verFile != "" {
		cand := filepath.Join(folder, filepath.Base(verFile))
		if store.FileExists(cand) {
			hp = cand
		}
	}
	if hp == "" || !store.FileExists(hp) {
		return nil, store.ErrStr("文件不存在: " + hp)
	}
	src := s.SrcForHostfile(hp)
	if src == "" {
		return nil, store.ErrStr("没有可播放的源")
	}
	proxySrc := ""
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		proxySrc = src
		src = "/api/lib/stream?lib=" + store.PyQuote(libname, "") + "&rel=" + store.PyQuote(rel, "")
		if verFile != "" {
			src += "&ver=" + store.PyQuote(verFile, "")
		}
	}
	key := "f:" + libname + ":" + rel
	pos := s.deps.Progress(key, filepath.Base(hp))
	limit := len(items)
	if limit > 300 {
		limit = 300
	}
	playlist := make([]map[string]any, 0, limit)
	for _, x := range items[:limit] {
		playlist = append(playlist, map[string]any{
			"id":   "f:" + store.PyQuote(libname, "") + ":" + store.PyQuote(x.Rel, ""),
			"rel":  x.Rel,
			"name": x.Name,
			"lib":  libname,
		})
	}
	curID := "f:" + store.PyQuote(libname, "") + ":" + store.PyQuote(rel, "")
	container := strings.TrimPrefix(strings.ToLower(filepath.Ext(hp)), ".")
	name := it.Name
	if name == "" {
		name = filepath.Base(folder)
	}
	return map[string]any{
		"ok": true, "id": curID, "kind": "folder", "lib": libname, "rel": rel,
		"name": name, "src": src, "codec": "", "acodec": "", "width": 0, "height": 0,
		"container": container, "duration_ticks": 0, "position_ticks": pos,
		"file": filepath.Base(hp), "versions": s.ItemVersions(it), "offline": true,
		"playlist": playlist, "index": idx, "proxy_src": proxySrc,
	}, nil
}

func (s *Service) Detail(libname, rel string) map[string]any {
	lib, _, _, _, it, ok := s.LibLookup(libname, rel)
	if !ok {
		return map[string]any{"error": "not found"}
	}
	_ = lib
	folder := it.Folder
	nfo := nfopkg.NfoFull(folder)
	var names []string
	if ents, err := os.ReadDir(folder); err == nil {
		for _, e := range ents {
			names = append(names, e.Name())
		}
	}
	poster := nfopkg.FindPoster(folder, names)
	backdrop := nfopkg.FindArt(folder, []string{"fanart", "backdrop", "thumb"})
	if backdrop == "" {
		backdrop = poster
	}
	size := store.FileSize(it.Path)
	q := func(p string) string { return "/api/lib/file?p=" + store.PyQuote(p, "") }
	plot := store.PyStr(nfo["plot"])
	if plot == "" {
		plot = store.PyStr(nfo["outline"])
	}
	if plot == "" {
		plot = it.Plot
	}
	plot = store.CleanPlot(plot)
	name := store.PyStr(nfo["title"])
	if name == "" {
		name = it.Name
	}
	year := store.PyStr(nfo["year"])
	premiere := store.PyStr(nfo["premiered"])
	studio := store.PyStr(nfo["studio"])
	runtime := store.PyStr(nfo["runtime"])
	num := store.PyStr(nfo["num"])
	tags, genres, actors := NfoList(nfo, "tags"), NfoList(nfo, "genres"), NfoList(nfo, "actors")
	posterURL, backdropURL := "", ""
	if poster != "" {
		posterURL = q(poster)
	}
	if backdrop != "" {
		backdropURL = q(backdrop)
	}
	return map[string]any{
		"id":   "f:" + store.PyQuote(libname, "") + ":" + store.PyQuote(rel, ""),
		"kind": "folder", "lib": libname, "rel": rel, "name": name,
		"plot": plot, "year": year, "premiere": premiere,
		"studio": studio, "runtime": runtime, "num": num,
		"tags": tags, "genres": genres, "actors": actors,
		"path": it.Path, "folder": folder, "poster": posterURL, "backdrop": backdropURL,
		"has_nfo": len(nfo) > 0, "width": 0, "height": 0, "size": size,
		"versions": s.ItemVersions(it),
	}
}

func NfoList(nfo map[string]any, key string) []string {
	if v, ok := nfo[key].([]string); ok && v != nil {
		return v
	}
	return []string{}
}

func (s *Service) FileBytes(libname, rel, p string) []byte {
	lib, ok := s.LibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil
	}
	root := s.deps.ResolveHostPath(lib.Path)
	if root == "" || !store.DirExists(root) {
		return nil
	}
	rootReal := store.RealPath(root)
	rp := store.RealPath(p)
	if !store.IsWithin(rootReal, rp) || !store.FileExists(rp) {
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

func (s *Service) PosterBytes(libname, rel string) []byte {
	lib, ok := s.LibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil
	}
	root := s.deps.ResolveHostPath(lib.Path)
	if root == "" || !store.DirExists(root) {
		return nil
	}
	rootReal := store.RealPath(root)
	relOrDot := rel
	if relOrDot == "" {
		relOrDot = "."
	}
	d := store.RealPath(filepath.Join(root, relOrDot))
	if !store.IsWithin(rootReal, d) {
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
	p := nfopkg.FindPoster(d, names)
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

func (s *Service) SrcForHostfile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		if u := ReadStrm(hp); u != "" {
			return "/api/emby/media?u=" + store.PyQuote(u, "")
		}
		return ""
	}
	return "/api/local/stream?p=" + store.PyQuote(hp, "")
}

// directSrcForHostfile returns the raw upstream URL for .strm entries so the
// browser can fetch it directly (ps2115 / strm302 handles UA/proxy itself).
// Local files keep using the MMA stream endpoint.
func (s *Service) DirectSrcForHostfile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		if u := ReadStrm(hp); u != "" {
			return u
		}
		return ""
	}
	return s.SrcForHostfile(hp)
}

// readStrm returns the first http(s) URL line in a .strm file.
func ReadStrm(hp string) string {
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
func (s *Service) AllowedMediaFile(hp string) bool {
	rp := store.RealPath(hp)
	roots := make([]string, 0, 8)
	// Only trust roots that are actually configured. An empty EmbyMediaHost
	// resolves to the process working directory (and an empty resolved root
	// used to fall back to "/"), which would expose arbitrary local files.
	if v := strings.TrimSpace(s.deps.EmbyMediaHost()); v != "" {
		if r := store.RealPath(v); r != "" {
			roots = append(roots, r)
		}
	}
	for _, l := range s.deps.Libraries() {
		if l.Source != "emby" {
			if r := s.deps.ResolveHostPath(l.Path); r != "" {
				roots = append(roots, store.RealPath(r))
			}
		}
	}
	for _, r := range roots {
		r = strings.TrimRight(r, "/")
		if r == "" {
			continue
		}
		if store.IsWithin(r, rp) {
			return true
		}
	}
	return false
}

func nowUnix() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

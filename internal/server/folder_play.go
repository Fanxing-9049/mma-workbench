package server

import (
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) folderPlay(libname, rel, verFile string) (map[string]any, error) {
	_, _, items, idx, it, ok := s.folderLibLookup(libname, rel)
	if !ok {
		return nil, store.ErrStr("未找到该条目")
	}
	folder := it.Folder
	hp := it.Path
	if verFile != "" {
		cand := filepath.Join(folder, pyBasename(verFile))
		if store.FileExists(cand) {
			hp = cand
		}
	}
	if hp == "" || !store.FileExists(hp) {
		return nil, store.ErrStr("文件不存在: " + hp)
	}
	src := s.srcForHostfile(hp)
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
	pos := s.prog.get(key, pyBasename(hp))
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
	plot := orEmpty(nfo["plot"])
	if plot == "" {
		plot = orEmpty(nfo["outline"])
	}
	if plot == "" {
		plot = it.Plot
	}
	plot = store.CleanPlot(plot)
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
		"id":   "f:" + store.PyQuote(libname, "") + ":" + store.PyQuote(rel, ""),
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

// libPosterBytes mirrors lib_poster_bytes.
func (s *Server) libPosterBytes(libname, rel string) []byte {
	lib, ok := s.folderLibByName(libname)
	if !ok || lib.Source != "folder" {
		return nil
	}
	root := s.resolveHostPath(lib.Path)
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

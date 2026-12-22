package server

import (
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"os"
	"path/filepath"
	"strings"
)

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

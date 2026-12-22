package server

import (
	"io/fs"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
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
	limit = store.ClampInt(limit, 4, 30)
	rawRoot := s.resolveHostPath(lib.Path)
	if rawRoot == "" || !store.DirExists(rawRoot) {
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
			it := FolderItem{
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

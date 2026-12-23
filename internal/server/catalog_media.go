package server

import (
	"fmt"
	"mma/internal/catalog"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

func numOf(name string) string { return catalog.NumOf(name) }

func catFirst(a ...string) string { return catalog.CatFirst(a...) }

func urlQ(s string) string { return url.QueryEscape(s) }

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func itemFolderRel(rel string) string { return catalog.ItemFolderRel(rel) }

func catalogVideoStem(v string) string { return catalog.VideoStem(v) }

// catUsable returns the catalog when it is enabled, open and has finished bootstrapping.
func (s *Server) catUsable() *Catalog {
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil || !c.isUsable() {
		return nil
	}
	return c
}

func (c *Catalog) isUsable() bool {
	if c == nil {
		return false
	}
	return atomic.LoadInt32(&c.usable) != 0
}

// catItemByPublic resolves a catalog public id to its joined item row.
func (s *Server) catItemByPublic(pub string) map[string]any {
	c := s.catUsable()
	if c == nil || pub == "" {
		return nil
	}
	rows := c.queryMaps(`select i.*, l.name as lib, l.source as lib_source, l.host_root as host_root
		from item i join library l on l.id=i.library_id where i.public_id=? and i.deleted_at=0 and l.enabled=1 limit 1`, pub)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func (s *Server) catQueryMaps(q string, args ...any) []map[string]any {
	c := s.catUsable()
	if c == nil {
		return nil
	}
	return c.queryMaps(q, args...)
}

// ---- episode helpers (mirrors v1 catalog.go) ----

func catalogItemFolderSeason(it map[string]any) (int, bool) {
	return catalog.ItemFolderSeason(it)
}

func catalogFileLabel(f map[string]any, episodeMode bool) string {
	return catalog.FileLabel(f, episodeMode)
}

func catalogIsShowItem(it map[string]any) bool { return catalog.IsShowItem(it) }

func catalogSortEpisodeFiles(files []map[string]any) bool {
	return catalog.SortEpisodeFiles(files)
}

// ---- version helpers ----

func catalogVersionNum(f map[string]any, itemNum string) string {
	return catalog.VersionNum(f, itemNum)
}

func catalogVersionTag(f map[string]any) string { return catalog.VersionTag(f) }

func catalogVersionUserState(v map[string]any, fid int64, mu, pr map[string]any) {
	catalog.VersionUserState(v, fid, mu, pr)
}

func (s *Server) catArtworkPathFile(pub, kind string, fid int64) string {
	it := s.catItemByPublic(pub)
	if it == nil || fid <= 0 {
		return ""
	}
	rows := s.catQueryMaps("select host_path, rel_path from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(it, "id"))
	if len(rows) == 0 {
		return ""
	}
	folder := filepath.Dir(mapStr(rows[0], "host_path"))
	if kind == "poster" {
		// Prefer the per-file card image next to the media file:
		// "foo cd2.strm" -> "foo cd2-poster.jpg". This is what multi-part
		// cards must show instead of the item's first poster.
		rel := mapStr(rows[0], "rel_path")
		base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			if p := filepath.Join(folder, base+"-poster"+ext); store.FileExists(p) {
				return p
			}
		}
		names := []string{}
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				names = append(names, e.Name())
			}
		}
		if p := findItemPoster(folder); p != "" {
			return p
		}
		if p := nfopkg.FindPoster(folder, names); p != "" {
			return p
		}
		return s.scrapeArtworkPath(pub, "poster")
	}
	if p := nfopkg.FindArt(folder, []string{"fanart", "backdrop", "thumb"}); p != "" {
		return p
	}
	return s.scrapeArtworkPath(pub, kind)
}

func (s *Server) catalogVersionPoster(pub string, fid int64, fallback string) (string, string) {
	if fid > 0 && s.catArtworkPathFile(pub, "poster", fid) != "" {
		return fmt.Sprintf("/api/emby/poster?id=%s&v=2&fid=%d", pub, fid), "version"
	}
	return fallback, "item"
}

func preferPosterPath(p string) string { return catalog.PreferPosterPath(p) }

// findItemPoster returns the first per-item "<name>-poster.<ext>" image in
// folder. It deliberately ignores a generic poster.jpg so a shared folder
// image cannot leak into another item's notification or poster response.
func findItemPoster(folder string) string {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		ext := filepath.Ext(low)
		switch ext {
		case ".jpg", ".jpeg", ".png", ".webp":
		default:
			continue
		}
		if strings.HasSuffix(strings.TrimSuffix(low, ext), "-poster") {
			return filepath.Join(folder, e.Name())
		}
	}
	return ""
}

func (s *Server) catArtworkPath(pub, kind string) string {
	it := s.catItemByPublic(pub)
	if it == nil {
		return ""
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", itemID)
	if len(files) == 0 {
		return ""
	}
	folder := filepath.Dir(mapStr(files[0], "host_path"))
	if hr := strings.TrimRight(mapStr(it, "host_root"), "/"); hr != "" {
		if rel := itemFolderRel(mapStr(it, "rel_dir")); rel != "" && rel != "." {
			folder = filepath.Join(hr, rel)
		}
	}
	if kind == "poster" {
		// Prefer the item's own "<name>-poster.jpg" over any DB/folder fallback
		// so a generic poster.jpg in the same folder cannot be shown for it.
		if p := findItemPoster(folder); p != "" {
			return preferPosterPath(p)
		}
	}
	q := "select rel_path from artwork where item_id=? and kind=? order by rel_path limit 1"
	if kind == "poster" {
		q = `select rel_path from artwork where item_id=? and kind=? order by case
			when lower(rel_path) like '%-poster.%' then 0
			when lower(rel_path) like 'poster.%' then 1
			else 2 end, rel_path limit 1`
	}
	rows := s.catQueryMaps(q, itemID, kind)
	if len(rows) > 0 {
		if p := filepath.Join(folder, mapStr(rows[0], "rel_path")); store.FileExists(p) {
			if kind == "poster" {
				return preferPosterPath(p)
			}
			return p
		}
	}
	if kind == "poster" {
		names := []string{}
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				names = append(names, e.Name())
			}
		}
		if p := findItemPoster(folder); p != "" {
			return p
		}
		if p := nfopkg.FindPoster(folder, names); p != "" {
			return p
		}
		return s.scrapeArtworkPath(pub, "poster")
	}
	if p := nfopkg.FindArt(folder, []string{"fanart", "backdrop", "thumb"}); p != "" {
		return p
	}
	return s.scrapeArtworkPath(pub, kind)
}

// ---- detail / play ----

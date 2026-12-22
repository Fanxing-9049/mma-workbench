package server

import (
	"fmt"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
)

var (
	numRe             = regexp.MustCompile(`^([A-Za-z0-9]+-\d+)`)
	catEpisodeCnLoose = regexp.MustCompile(`第\s*(\d{1,4})\s*集`)
)

func numOf(name string) string {
	if m := numRe.FindStringSubmatch(strings.TrimSpace(name)); len(m) > 1 {
		return m[1]
	}
	return ""
}

func catFirst(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func urlQ(s string) string { return url.QueryEscape(s) }

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func itemFolderRel(rel string) string {
	if i := strings.Index(rel, "#"); i >= 0 {
		return rel[:i]
	}
	return rel
}

func catalogVideoStem(v string) string {
	return strings.TrimSuffix(v, filepath.Ext(v))
}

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
	rel := strings.TrimSpace(mapStr(it, "rel_dir"))
	if rel == "" {
		return 0, false
	}
	return catalogFolderSeason(filepath.ToSlash(rel) + "/x")
}

func catalogFileLabel(f map[string]any, episodeMode bool) string {
	if episodeMode {
		if s, e, ok := catalogEpisodeInfoLoose(mapStr(f, "rel_path")); ok {
			if s == 0 {
				return fmt.Sprintf("特别篇%d", e)
			}
			if s > 1 {
				return fmt.Sprintf("S%02dE%02d", s, e)
			}
			return fmt.Sprintf("第%d集", e)
		}
		if stem := strings.TrimSpace(catalogVideoStem(filepath.Base(mapStr(f, "rel_path")))); stem != "" {
			return stem
		}
	}
	return catFirst(mapStr(f, "version_label"), "默认")
}

func catalogIsShowItem(it map[string]any) bool {
	hr := strings.TrimRight(mapStr(it, "host_root"), "/")
	rel := itemFolderRel(mapStr(it, "rel_dir"))
	if hr == "" || rel == "" || rel == "." {
		return false
	}
	return store.FileExists(filepath.Join(hr, rel, "tvshow.nfo"))
}

func catalogSortEpisodeFiles(files []map[string]any) bool {
	if len(files) == 0 {
		return false
	}
	strict, loose := 0, 0
	eps := map[int]bool{}
	for _, f := range files {
		if _, e, ok := catalogEpisodeInfo(mapStr(f, "rel_path")); ok {
			strict++
			loose++
			eps[e] = true
		} else if _, e, ok := catalogEpisodeInfoLoose(mapStr(f, "rel_path")); ok {
			loose++
			eps[e] = true
		}
	}
	okMode := strict == len(files)
	if !okMode && len(files) > 1 {
		okMode = loose >= 2 && loose*2 >= len(files) && len(eps) >= 2
	}
	if !okMode {
		return false
	}
	sort.SliceStable(files, func(i, j int) bool {
		si, ei, oki := catalogEpisodeInfoLoose(mapStr(files[i], "rel_path"))
		sj, ej, okj := catalogEpisodeInfoLoose(mapStr(files[j], "rel_path"))
		if oki != okj {
			return oki
		}
		if oki && okj {
			ki, kj := si, sj
			if ki == 0 {
				ki = 1 << 30
			}
			if kj == 0 {
				kj = 1 << 30
			}
			if ki != kj {
				return ki < kj
			}
			if ei != ej {
				return ei < ej
			}
		}
		return mapStr(files[i], "rel_path") < mapStr(files[j], "rel_path")
	})
	return true
}

// ---- version helpers ----

func catalogVersionNum(f map[string]any, itemNum string) string {
	rel := mapStr(f, "rel_path")
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if n := numOf(base); n != "" {
		return n
	}
	if n := numOf(filepath.Base(filepath.Dir(rel))); n != "" {
		return n
	}
	return itemNum
}

func catalogVersionTag(f map[string]any) string {
	base := filepath.Base(mapStr(f, "rel_path"))
	if vl := mapStr(f, "version_label"); vl != "" && vl != "默认" {
		return vl
	}
	if tag := nfopkg.VerLabel(base, int(mapInt64Must(f, "width")), int(mapInt64Must(f, "height"))); tag != "" && tag != "默认" {
		return tag
	}
	low := strings.ToLower(base)
	parts := []string{}
	if strings.Contains(low, "4k") || strings.Contains(low, "2160p") {
		parts = append(parts, "4K")
	} else if strings.Contains(low, "1080p") {
		parts = append(parts, "1080p")
	} else if strings.Contains(low, "720p") {
		parts = append(parts, "720p")
	}
	if strings.Contains(low, "ltx") || strings.Contains(low, "破解") || strings.Contains(low, "流出") {
		parts = append(parts, "破解")
	}
	if strings.Contains(low, "无码") || strings.Contains(low, "uncensored") {
		parts = append(parts, "无码")
	}
	if strings.Contains(low, "中字") || strings.Contains(low, "chs") || strings.Contains(low, "cht") || strings.Contains(low, "sub") {
		parts = append(parts, "中字")
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}
	return "默认"
}

func catalogVersionUserState(v map[string]any, fid int64, mu, pr map[string]any) {
	v["file_id"] = fid
	fav, played := false, false
	if mu != nil {
		fav = mapInt64Must(mu, "favorite") == 1
		played = mapInt64Must(mu, "played") == 1
	}
	v["favorite"] = fav
	v["played"] = played
	var pos, dur int64
	if pr != nil {
		pos = mapInt64Must(pr, "position_ms")
		dur = mapInt64Must(pr, "duration_ms")
	}
	v["progress_ms"] = pos
	v["duration_ms"] = dur
	pct := int64(0)
	if dur > 0 {
		pct = pos * 100 / dur
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
	}
	v["progress_pct"] = pct
}

func (s *Server) catArtworkPathFile(pub, kind string, fid int64) string {
	it := s.catItemByPublic(pub)
	if it == nil || fid <= 0 {
		return ""
	}
	rows := s.catQueryMaps("select host_path from media_file where id=? and item_id=? limit 1", fid, mapInt64Must(it, "id"))
	if len(rows) == 0 {
		return ""
	}
	folder := filepath.Dir(mapStr(rows[0], "host_path"))
	if kind == "poster" {
		names := []string{}
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				names = append(names, e.Name())
			}
		}
		return nfopkg.FindPoster(folder, names)
	}
	return nfopkg.FindArt(folder, []string{"fanart", "backdrop", "thumb"})
}

func (s *Server) catalogVersionPoster(pub string, fid int64, fallback string) (string, string) {
	if fid > 0 && s.catArtworkPathFile(pub, "poster", fid) != "" {
		return fmt.Sprintf("/api/emby/poster?id=%s&v=2&fid=%d", pub, fid), "version"
	}
	return fallback, "item"
}

// preferPosterPath repairs legacy artwork rows that pointed at a landscape
// fanart/full-jacket image: use the sibling poster image when present.
func preferPosterPath(p string) string {
	low := strings.ToLower(filepath.Base(p))
	if !strings.Contains(low, "fanart") {
		return p
	}
	dir := filepath.Dir(p)
	base := filepath.Base(p)
	// Case-insensitive replace of "fanart" with "poster" in the file name.
	if i := strings.Index(strings.ToLower(base), "fanart"); i >= 0 {
		cand := filepath.Join(dir, base[:i]+"poster"+base[i+len("fanart"):])
		if store.FileExists(cand) {
			return cand
		}
	}
	names := []string{}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			names = append(names, e.Name())
		}
	}
	if cand := nfopkg.FindPoster(dir, names); cand != "" {
		return cand
	}
	return p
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
	rows := s.catQueryMaps("select rel_path from artwork where item_id=? and kind=? limit 1", itemID, kind)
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
		return nfopkg.FindPoster(folder, names)
	}
	return nfopkg.FindArt(folder, []string{"fanart", "backdrop", "thumb"})
}

// ---- detail / play ----

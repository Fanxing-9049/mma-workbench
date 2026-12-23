package catalog

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	nfopkg "mma/internal/nfo"
	"mma/internal/store"
)

// VideoStem strips the file extension.
func VideoStem(v string) string {
	return strings.TrimSuffix(v, filepath.Ext(v))
}

// ItemFolderSeason derives a season number from the item's rel_dir.
func ItemFolderSeason(it map[string]any) (int, bool) {
	rel := strings.TrimSpace(MapStr(it, "rel_dir"))
	if rel == "" {
		return 0, false
	}
	return FolderSeason(filepath.ToSlash(rel) + "/x")
}

// FileLabel renders the display label for a media file row.
func FileLabel(f map[string]any, episodeMode bool) string {
	rel := MapStr(f, "rel_path")
	if _, ok := PartInfo(rel); ok {
		if lab := PartLabel(rel); lab != "" {
			return lab
		}
	}
	if episodeMode {
		if s, e, ok := EpisodeInfoLoose(MapStr(f, "rel_path")); ok {
			if s == 0 {
				return fmt.Sprintf("特别篇%d", e)
			}
			if s > 1 {
				return fmt.Sprintf("S%02dE%02d", s, e)
			}
			return fmt.Sprintf("第%d集", e)
		}
		if n, ok := PartInfo(MapStr(f, "rel_path")); ok {
			return fmt.Sprintf("第%d集", n)
		}
		if stem := strings.TrimSpace(VideoStem(filepath.Base(MapStr(f, "rel_path")))); stem != "" {
			return stem
		}
	}
	return CatFirst(MapStr(f, "version_label"), "默认")
}

// IsShowItem reports whether the item folder contains a tvshow.nfo.
func IsShowItem(it map[string]any) bool {
	hr := strings.TrimRight(MapStr(it, "host_root"), "/")
	rel := ItemFolderRel(MapStr(it, "rel_dir"))
	if hr == "" || rel == "" || rel == "." {
		return false
	}
	return store.FileExists(filepath.Join(hr, rel, "tvshow.nfo"))
}

// SortEpisodeFiles detects episode naming and sorts files by season/episode.
func SortEpisodeFiles(files []map[string]any) bool {
	if len(files) == 0 {
		return false
	}
	strict, loose := 0, 0
	eps := map[int]bool{}
	for _, f := range files {
		if _, e, ok := EpisodeInfo(MapStr(f, "rel_path")); ok {
			strict++
			loose++
			eps[e] = true
		} else if _, e, ok := EpisodeInfoLoose(MapStr(f, "rel_path")); ok {
			loose++
			eps[e] = true
		}
	}
	okMode := strict == len(files)
	if !okMode && len(files) > 1 {
		okMode = loose >= 2 && loose*2 >= len(files) && len(eps) >= 2
	}
	if !okMode && len(files) > 1 {
		// Multi-part movie (CD1/CD2, Part 1/2, Disc 1...): every file must
		// carry a part marker and the numbers must be distinct.
		parts := map[int]bool{}
		allParts := true
		for _, f := range files {
			if n, ok := PartInfo(MapStr(f, "rel_path")); ok {
				parts[n] = true
			} else {
				allParts = false
				break
			}
		}
		if allParts && len(parts) == len(files) && len(parts) >= 2 {
			sort.SliceStable(files, func(i, j int) bool {
				ni, _ := PartInfo(MapStr(files[i], "rel_path"))
				nj, _ := PartInfo(MapStr(files[j], "rel_path"))
				return ni < nj
			})
			// Multi-part movies are not TV episodes: sort them, but report
			// non-episode mode so the UI shows cd1/cd2 labels instead of SxxExx.
			return false
		}
	}
	if !okMode {
		return false
	}
	sort.SliceStable(files, func(i, j int) bool {
		si, ei, oki := EpisodeInfoLoose(MapStr(files[i], "rel_path"))
		sj, ej, okj := EpisodeInfoLoose(MapStr(files[j], "rel_path"))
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
		return MapStr(files[i], "rel_path") < MapStr(files[j], "rel_path")
	})
	return true
}

// VersionNum derives the version number for a file row.
func VersionNum(f map[string]any, itemNum string) string {
	rel := MapStr(f, "rel_path")
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if n := NumOf(base); n != "" {
		return n
	}
	if n := NumOf(filepath.Base(filepath.Dir(rel))); n != "" {
		return n
	}
	return itemNum
}

// VersionTag derives the version tag (resolution/source/censor) for a file row.
func VersionTag(f map[string]any) string {
	base := filepath.Base(MapStr(f, "rel_path"))
	if vl := MapStr(f, "version_label"); vl != "" && vl != "默认" {
		return vl
	}
	if tag := nfopkg.VerLabel(base, int(MapInt64Must(f, "width")), int(MapInt64Must(f, "height"))); tag != "" && tag != "默认" {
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

// VersionUserState fills per-user favorite/played/progress fields on a version map.
func VersionUserState(v map[string]any, fid int64, mu, pr map[string]any) {
	v["file_id"] = fid
	fav, played := false, false
	if mu != nil {
		fav = MapInt64Must(mu, "favorite") == 1
		played = MapInt64Must(mu, "played") == 1
	}
	v["favorite"] = fav
	v["played"] = played
	var pos, dur int64
	if pr != nil {
		pos = MapInt64Must(pr, "position_ms")
		dur = MapInt64Must(pr, "duration_ms")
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

// PreferPosterPath repairs legacy artwork rows that pointed at a landscape
// fanart/full-jacket image: use the sibling poster image when present.
func PreferPosterPath(p string) string {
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

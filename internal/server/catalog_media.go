package server

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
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
	return fileExists(filepath.Join(hr, rel, "tvshow.nfo"))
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
	if tag := verLabel(base, int(mapInt64Must(f, "width")), int(mapInt64Must(f, "height"))); tag != "" && tag != "默认" {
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
		return findPoster(folder, names)
	}
	return findArt(folder, []string{"fanart", "backdrop", "thumb"})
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
		if fileExists(cand) {
			return cand
		}
	}
	names := []string{}
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			names = append(names, e.Name())
		}
	}
	if cand := findPoster(dir, names); cand != "" {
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
		if p := filepath.Join(folder, mapStr(rows[0], "rel_path")); fileExists(p) {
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
		return findPoster(folder, names)
	}
	return findArt(folder, []string{"fanart", "backdrop", "thumb"})
}

// ---- detail / play ----

func (s *Server) catalogDetail(pub, userKey string) map[string]any {
	if userKey == "" {
		userKey = "default"
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return nil
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps(`select * from media_file where item_id=? order by is_primary desc, id`, itemID)
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	mediaState := map[int64]map[string]any{}
	for _, r := range s.userQueryMaps("select media_file_id, favorite, played from media_user where item_id=? and user_key=?", itemID, userKey) {
		mediaState[mapInt64Must(r, "media_file_id")] = r
	}
	progressState := map[int64]map[string]any{}
	for _, r := range s.userQueryMaps("select media_file_id, position_ms, duration_ms from play_progress where item_id=? and user_key=?", itemID, userKey) {
		progressState[mapInt64Must(r, "media_file_id")] = r
	}
	itemNum := catFirst(mapStr(it, "num"), numOf(mapStr(it, "title")))
	itemSeason, hasItemSeason := catalogItemFolderSeason(it)
	itemPoster := fmt.Sprintf("/api/emby/poster?id=%s&v=%d", pub, mapInt64Must(it, "poster_ver"))
	versions := []map[string]any{}
	probes := s.mediaProbesForFiles(files)
	var primaryHost string
	var width, height, size, durationMs int64
	for _, f := range files {
		fid := mapInt64Must(f, "id")
		pr := probes[fid]
		fw, fh := mapInt64Must(f, "width"), mapInt64Must(f, "height")
		if fw == 0 && pr.Width > 0 {
			fw = pr.Width
		}
		if fh == 0 && pr.Height > 0 {
			fh = pr.Height
		}
		subs := s.catQueryMaps("select * from subtitle where media_file_id=?", fid)
		host := mapStr(f, "host_path")
		if primaryHost == "" {
			primaryHost = host
			width, height, size = fw, fh, mapInt64Must(f, "size")
			durationMs = pr.DurationMs
		}
		v := map[string]any{
			"id": pub, "file": mapStr(f, "rel_path"), "label": catalogFileLabel(f, episodeMode),
			"kind": mapStr(f, "kind"), "size": mapInt64Must(f, "size"), "width": fw, "height": fh,
			"duration_ms": pr.DurationMs, "vcodec": pr.VCodec, "acodec": pr.ACodec,
			"extZh": len(subs) > 0, "current": mapInt64Must(f, "is_primary") == 1,
		}
		vNum := catalogVersionNum(f, itemNum)
		vTag := catalogVersionTag(f)
		vPoster, vScope := s.catalogVersionPoster(pub, fid, itemPoster)
		v["num"] = vNum
		v["version_tag"] = vTag
		v["poster"] = vPoster
		v["poster_scope"] = vScope
		v["has_poster"] = mapInt64Must(it, "has_poster") > 0 || vScope == "version"
		v["has_overview"] = mapInt64Must(it, "has_overview") > 0
		v["path"] = host
		v["folder"] = filepath.Dir(host)
		catalogVersionUserState(v, fid, mediaState[fid], progressState[fid])
		if episodeMode {
			se, ep, _ := catalogEpisodeInfoLoose(mapStr(f, "rel_path"))
			if hasItemSeason && se > 0 {
				se = itemSeason
			}
			v["season"] = se
			v["episode"] = ep
			v["episode_code"] = fmt.Sprintf("S%02dE%02d", se, ep)
		}
		versions = append(versions, v)
	}
	poster := itemPoster
	backdrop := ""
	if len(s.catQueryMaps("select 1 from artwork where item_id=? and kind='backdrop' limit 1", itemID)) > 0 {
		backdrop = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop", pub)
	}
	lib := mapStr(it, "lib")
	var fav, played int64
	if udb := s.userDB(); udb != nil {
		_ = udb.QueryRow("select favorite, played from item_user where item_id=? and user_key=?", itemID, userKey).Scan(&fav, &played)
	}
	if episodeMode && len(versions) > 0 {
		all := true
		for _, v := range versions {
			if p, _ := v["played"].(bool); !p {
				all = false
				break
			}
		}
		if all {
			played = 1
		} else {
			played = 0
		}
	}
	prem := ""
	if pd := mapInt64Must(it, "premiere_date"); pd > 0 {
		prem = time.Unix(pd, 0).Format("2006-01-02")
	}
	out := map[string]any{
		"id": pub, "name": mapStr(it, "title"), "lib": lib, "plot": mapStr(it, "overview"),
		"year": mapStr(it, "year"), "premiere": prem, "studio": mapStr(it, "studio"), "runtime": mapStr(it, "runtime"),
		"num":  catFirst(mapStr(it, "num"), numOf(mapStr(it, "title"))),
		"tags": jsonStrArr(mapStr(it, "tags")), "genres": jsonStrArr(mapStr(it, "genres")), "actors": jsonStrArr(mapStr(it, "actors")),
		"path": primaryHost, "folder": filepath.Dir(primaryHost), "poster": poster, "backdrop": backdrop,
		"has_nfo": mapInt64Must(it, "nfo_mtime") > 0 || mapInt64Must(it, "has_overview") > 0, "has_poster": mapInt64Must(it, "has_poster") > 0, "has_overview": mapInt64Must(it, "has_overview") > 0, "width": width, "height": height, "duration_ms": durationMs,
		"original": mapStr(it, "original"), "series": mapStr(it, "series"), "label": mapStr(it, "label"), "publisher": mapStr(it, "publisher"),
		"size": size, "versions": versions, "episode_mode": episodeMode,
		"favorite": fav == 1, "played": played == 1,
	}
	eligible, info, linked := s.mdcItemState(it)
	applyMdcState(out, eligible, info, linked)
	return out
}

func jsonStrArr(s string) []string {
	out := []string{}
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

func (s *Server) catalogPlay(pub, ver, userKey string) (map[string]any, error) {
	if userKey == "" {
		userKey = "default"
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return nil, fmt.Errorf("item not found")
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps(`select * from media_file where item_id=? order by is_primary desc, id`, itemID)
	if len(files) == 0 {
		return nil, fmt.Errorf("no media file")
	}
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	mediaState := map[int64]map[string]any{}
	for _, r := range s.userQueryMaps("select media_file_id, favorite, played from media_user where item_id=? and user_key=?", itemID, userKey) {
		mediaState[mapInt64Must(r, "media_file_id")] = r
	}
	progressState := map[int64]map[string]any{}
	for _, r := range s.userQueryMaps("select media_file_id, position_ms, duration_ms from play_progress where item_id=? and user_key=?", itemID, userKey) {
		progressState[mapInt64Must(r, "media_file_id")] = r
	}
	itemNum := catFirst(mapStr(it, "num"), numOf(mapStr(it, "title")))
	itemSeason, hasItemSeason := catalogItemFolderSeason(it)
	itemPoster := fmt.Sprintf("/api/emby/poster?id=%s&v=%d", pub, mapInt64Must(it, "poster_ver"))
	chosen := catalogPickFile(files, ver)
	if chosen == nil {
		chosen = files[0]
	}
	hostFile := mapStr(chosen, "host_path")
	src := s.srcForHostfile(hostFile)
	if src == "" {
		return nil, fmt.Errorf("没有可播放的源: %s", hostFile)
	}
	if strings.HasPrefix(src, "/api/emby/media") {
		src = "/api/stream?id=" + urlQ(pub)
		if ver != "" {
			src += "&ver=" + urlQ(filepath.ToSlash(mapStr(chosen, "rel_path")))
		}
	}
	versions := []map[string]any{}
	for _, f := range files {
		subs := s.catQueryMaps("select 1 from subtitle where media_file_id=? limit 1", mapInt64Must(f, "id"))
		v := map[string]any{
			"id": pub, "file": mapStr(f, "rel_path"), "label": catalogFileLabel(f, episodeMode),
			"kind": mapStr(f, "kind"), "size": mapInt64Must(f, "size"), "width": mapInt64Must(f, "width"), "height": mapInt64Must(f, "height"),
			"extZh": len(subs) > 0, "current": mapInt64Must(f, "id") == mapInt64Must(chosen, "id"),
		}
		fid := mapInt64Must(f, "id")
		vNum := catalogVersionNum(f, itemNum)
		vTag := catalogVersionTag(f)
		vPoster, vScope := s.catalogVersionPoster(pub, fid, itemPoster)
		v["num"] = vNum
		v["version_tag"] = vTag
		v["poster"] = vPoster
		v["poster_scope"] = vScope
		v["has_poster"] = mapInt64Must(it, "has_poster") > 0 || vScope == "version"
		v["has_overview"] = mapInt64Must(it, "has_overview") > 0
		v["path"] = mapStr(f, "host_path")
		v["folder"] = filepath.Dir(mapStr(f, "host_path"))
		catalogVersionUserState(v, fid, mediaState[fid], progressState[fid])
		if episodeMode {
			se, ep, _ := catalogEpisodeInfoLoose(mapStr(f, "rel_path"))
			if hasItemSeason && se > 0 {
				se = itemSeason
			}
			v["season"] = se
			v["episode"] = ep
			v["episode_code"] = fmt.Sprintf("S%02dE%02d", se, ep)
		}
		versions = append(versions, v)
	}
	subsOut := []map[string]any{}
	for i, sub := range s.catQueryMaps("select * from subtitle where media_file_id=? order by rel_path", mapInt64Must(chosen, "id")) {
		subsOut = append(subsOut, map[string]any{
			"file": mapStr(sub, "rel_path"), "label": catFirst(mapStr(sub, "label"), "外挂字幕"), "lang": mapStr(sub, "lang"),
			"url": "/api/catalog/subtitle?id=" + urlQ(pub) + "&file=" + urlQ(mapStr(sub, "rel_path")) + "&fid=" + strconv.FormatInt(mapInt64Must(chosen, "id"), 10), "default": i == 0,
		})
	}
	var pos int64
	if udb := s.userDB(); udb != nil {
		_ = udb.QueryRow("select position_ms from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, mapInt64Must(chosen, "id"), userKey).Scan(&pos)
	}
	fid := mapInt64Must(chosen, "id")
	pr := s.mediaProbeCached(fid, hostFile)
	if strings.HasSuffix(strings.ToLower(hostFile), ".strm") {
		pr = s.mediaProbeStrmCachedTimeout(fid, hostFile, 2500*time.Millisecond)
	}
	vcodec, acodec, tag := pr.VCodec, pr.ACodec, pr.CodecTag
	playW, playH := mapInt64Must(chosen, "width"), mapInt64Must(chosen, "height")
	if playW == 0 && pr.Width > 0 {
		playW = pr.Width
	}
	if playH == 0 && pr.Height > 0 {
		playH = pr.Height
	}
	playContainer := mapStr(chosen, "container")
	if (playContainer == "" || playContainer == "strm") && pr.Container != "" {
		playContainer = pr.Container
	}
	switch {
	case strings.Contains(playContainer, "mp4"):
		playContainer = "mp4"
	case strings.Contains(playContainer, "matroska"):
		playContainer = "mkv"
	}
	selNum := catalogVersionNum(chosen, itemNum)
	selTag := catalogVersionTag(chosen)
	selPoster, selScope := s.catalogVersionPoster(pub, mapInt64Must(chosen, "id"), itemPoster)
	proxySrc := ""
	if strings.HasPrefix(src, "/api/stream") {
		proxySrc = src + "&proxy=1"
	}
	return map[string]any{
		"ok": true, "id": pub, "name": mapStr(it, "title"), "lib": mapStr(it, "lib"), "src": src, "proxy_src": proxySrc,
		"codec": vcodec, "acodec": acodec, "codec_tag": tag,
		"width": playW, "height": playH,
		"container": playContainer, "duration_ms": pr.DurationMs, "duration_ticks": pr.DurationMs * 10000, "position_ticks": pos * 10000,
		"file": filepath.Base(hostFile), "versions": versions, "episode_mode": episodeMode, "offline": true, "subtitles": subsOut,
		"num": selNum, "version_tag": selTag, "poster": selPoster, "poster_scope": selScope,
	}, nil
}

func catalogPickFile(files []map[string]any, ver string) map[string]any {
	if len(files) == 0 {
		return nil
	}
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return files[0]
	}
	want := filepath.ToSlash(ver)
	for _, f := range files {
		if filepath.ToSlash(mapStr(f, "rel_path")) == want {
			return f
		}
	}
	for _, f := range files {
		if filepath.ToSlash(mapStr(f, "host_path")) == want {
			return f
		}
	}
	wb := filepath.Base(ver)
	var found map[string]any
	n := 0
	for _, f := range files {
		if filepath.Base(filepath.ToSlash(mapStr(f, "rel_path"))) == wb {
			found = f
			n++
		}
	}
	if n == 1 {
		return found
	}
	return files[0]
}

func (s *Server) catHostFile(pub, ver string) string {
	it := s.catItemByPublic(pub)
	if it == nil {
		return ""
	}
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", mapInt64Must(it, "id"))
	if f := catalogPickFile(files, ver); f != nil {
		return mapStr(f, "host_path")
	}
	return ""
}

func (s *Server) catalogPlaylist(pub string, limit int) map[string]any {
	return s.catalogPlaylistWindow(pub, limit, -1)
}

// catalogPlaylistWindow returns a window of same-prefix items. offset < 0 means
// center the window around the current item; offset >= 0 starts at that absolute
// position (used by the viewer to continue auto-next past the current window).
func (s *Server) catalogPlaylistWindow(pub string, limit, offset int) map[string]any {
	it := s.catItemByPublic(pub)
	if it == nil {
		return nil
	}
	if limit <= 0 {
		limit = 60
	}
	name := mapStr(it, "title")
	libID := mapInt64Must(it, "library_id")
	re := regexp.MustCompile(`^([A-Za-z0-9]+)-`)
	single := map[string]any{"items": []map[string]any{{"id": pub, "name": name}}, "index": 0, "sid": "", "total": 1, "pos": 0, "start": 0}
	if m := re.FindStringSubmatch(name); len(m) > 1 {
		pre := m[1] + "-"
		// 先算出当前条目在整组同前缀条目中的真实位置，再按窗口取 limit 条。
		// 不能只查前 300 条再找当前条目：前缀条目可能上千条，超出窗口时 pos=-1 会退回第 0 条（播错资源）。
		cntRows := s.catQueryMaps(`select count(*) as n from item
			where library_id=? and deleted_at=0 and title like ?`, libID, pre+"%")
		total := 0
		if len(cntRows) > 0 {
			total = int(mapInt64Must(cntRows[0], "n"))
		}
		if total <= 0 {
			return single
		}
		posRows := s.catQueryMaps(`select count(*) as n from item
			where library_id=? and deleted_at=0 and title like ?
			  and (title < ? or (title = ? and public_id < ?))`, libID, pre+"%", name, name, pub)
		pos := -1
		if len(posRows) > 0 {
			pos = int(mapInt64Must(posRows[0], "n"))
		}
		if pos < 0 || pos >= total {
			return single
		}
		start := pos - limit/3
		if offset >= 0 {
			start = offset
			if start > total {
				start = total
			}
		} else {
			if start < 0 {
				start = 0
			}
			if start+limit > total {
				start = total - limit
				if start < 0 {
					start = 0
				}
			}
		}
		rows := s.catQueryMaps(`select public_id as id, title as name from item
			where library_id=? and deleted_at=0 and title like ? order by title, public_id limit ? offset ?`,
			libID, pre+"%", limit, start)
		if len(rows) == 0 {
			return single
		}
		idx := pos - start
		if idx < 0 || idx >= len(rows) || mapStr(rows[idx], "id") != pub {
			idx = -1
			for i, x := range rows {
				if mapStr(x, "id") == pub {
					idx = i
					break
				}
			}
			// An explicit offset window may legitimately not contain the current
			// item (e.g. fetching the next page from the last item of a window).
			if idx < 0 && offset < 0 {
				return single
			}
		}
		items := make([]map[string]any, 0, len(rows))
		for _, x := range rows {
			items = append(items, map[string]any{"id": mapStr(x, "id"), "name": mapStr(x, "name")})
		}
		return map[string]any{"items": items, "index": idx, "sid": "", "total": total, "pos": pos, "start": start}
	}
	return single
}

// ---- user state ----

func (s *Server) catalogRecomputeEpisodeItemPlayed(itemID, now int64, userKey string) {
	if userKey == "" {
		userKey = "default"
	}
	c := s.catUsable()
	udb := s.userDB()
	if c == nil || udb == nil {
		return
	}
	var total, playedCnt int64
	_ = c.db.QueryRow("select count(*) from media_file where item_id=?", itemID).Scan(&total)
	_ = udb.QueryRow("select count(*) from media_user where item_id=? and user_key=? and played=1", itemID, userKey).Scan(&playedCnt)
	if total > 0 && playedCnt >= total {
		_, _ = udb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?,?,0,1,?)
			on conflict(item_id,user_key) do update set played=1`, itemID, userKey, now)
	} else {
		_, _ = udb.Exec("update item_user set played=0 where item_id=? and user_key=? and played=1", itemID, userKey)
	}
}

func (s *Server) catalogProgressSave(pub, ver string, ticks, durTicks int64, stopped bool, userKey string) bool {
	if userKey == "" {
		userKey = "default"
	}
	c := s.catUsable()
	udb := s.userDB()
	it := s.catItemByPublic(pub)
	if c == nil || udb == nil || it == nil {
		return false
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	if len(files) == 0 {
		return false
	}
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	fid := mapInt64Must(files[0], "id")
	if ver != "" {
		for _, f := range files {
			if filepath.Base(mapStr(f, "host_path")) == filepath.Base(ver) {
				fid = mapInt64Must(f, "id")
				break
			}
		}
	}
	ms := ticks / 10000
	durMs := durTicks / 10000
	finished := stopped
	if durMs > 0 {
		if ms >= durMs*95/100 {
			finished = true
		}
		if durMs > 20*60*1000 && durMs-ms <= 60000 && ms >= durMs/2 {
			finished = true
		}
	}
	if stopped {
		ms = 0
	}
	event := "progress"
	if finished {
		event = "stop"
	}
	now := time.Now().Unix()
	s.userWriteMu.Lock()
	defer s.userWriteMu.Unlock()
	if ms <= 0 || finished {
		if finished {
			if episodeMode {
				_, _ = udb.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey)
			} else {
				_, _ = udb.Exec("delete from play_progress where item_id=? and user_key=?", itemID, userKey)
			}
		} else {
			_, _ = udb.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fid, userKey)
		}
	} else {
		_, _ = udb.Exec(`insert into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at)
			values(?,?,?,?,?,?)
			on conflict(item_id,media_file_id,user_key) do update set position_ms=excluded.position_ms,duration_ms=excluded.duration_ms,updated_at=excluded.updated_at`,
			itemID, fid, userKey, ms, durMs, now)
	}
	if ticks > 0 {
		_, _ = udb.Exec(`insert into play_history(item_id,media_file_id,user_key,position_ms,last_event,play_count,last_played_at)
			values(?,?,?,?,?,1,?)
			on conflict(item_id,media_file_id,user_key) do update set
				position_ms=excluded.position_ms,
				last_event=excluded.last_event,
				last_played_at=excluded.last_played_at,
				play_count=play_history.play_count + case when play_history.last_event='stop' and excluded.last_event!='stop' then 1 else 0 end`,
			itemID, fid, userKey, ms, event, now)
	}
	if episodeMode {
		if finished {
			_, _ = udb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?,?,0,1,?)
				on conflict(item_id,media_file_id,user_key) do update set played=1, updated_at=excluded.updated_at`, itemID, fid, userKey, now)
		} else if ms > 0 {
			_, _ = udb.Exec("update media_user set played=0 where item_id=? and media_file_id=? and user_key=? and played=1", itemID, fid, userKey)
		}
		s.catalogRecomputeEpisodeItemPlayed(itemID, now, userKey)
	} else {
		if finished {
			_, _ = udb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?,?,0,1,?)
				on conflict(item_id,user_key) do update set played=1`, itemID, userKey, now)
		} else if ms > 0 {
			_, _ = udb.Exec("update item_user set played=0 where item_id=? and user_key=? and played=1", itemID, userKey)
		}
	}
	s.homeCachesClear()
	return true
}

func (s *Server) catalogAction(pub, act string, fileID int64, userKey string) bool {
	if userKey == "" {
		userKey = "default"
	}
	c := s.catUsable()
	udb := s.userDB()
	it := s.catItemByPublic(pub)
	if c == nil || udb == nil || it == nil {
		return false
	}
	itemID := mapInt64Must(it, "id")
	files := s.catQueryMaps("select * from media_file where item_id=? order by is_primary desc, id", itemID)
	episodeMode := catalogSortEpisodeFiles(files)
	if !episodeMode && len(files) > 1 && catalogIsShowItem(it) {
		episodeMode = true
	}
	fav, played := -1, -1
	switch act {
	case "favorite":
		fav = 1
	case "unfavorite":
		fav = 0
	case "played":
		played = 1
	case "unplayed":
		played = 0
	default:
		return false
	}
	now := time.Now().Unix()
	s.userWriteMu.Lock()
	defer s.userWriteMu.Unlock()
	if fileID > 0 {
		found := false
		for _, f := range files {
			if mapInt64Must(f, "id") == fileID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		_, _ = udb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?,?,?,?,?)
			on conflict(item_id,media_file_id,user_key) do update set favorite=case when ?>=0 then ? else favorite end,
			played=case when ?>=0 then ? else played end, updated_at=excluded.updated_at`,
			itemID, fileID, userKey, maxInt(fav, 0), maxInt(played, 0), now, fav, fav, played, played)
		if act == "played" {
			_, _ = udb.Exec("delete from play_progress where item_id=? and media_file_id=? and user_key=?", itemID, fileID, userKey)
			s.homeCachesClear()
		}
		if episodeMode && (act == "played" || act == "unplayed") {
			s.catalogRecomputeEpisodeItemPlayed(itemID, now, userKey)
		}
		return true
	}
	_, _ = udb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(?,?,?,?,?)
		on conflict(item_id,user_key) do update set favorite=case when ?>=0 then ? else favorite end,
		played=case when ?>=0 then ? else played end, updated_at=excluded.updated_at`,
		itemID, userKey, maxInt(fav, 0), maxInt(played, 0), now, fav, fav, played, played)
	if episodeMode && (act == "played" || act == "unplayed") {
		for _, f := range files {
			fid := mapInt64Must(f, "id")
			_, _ = udb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(?,?,?,0,?,?)
				on conflict(item_id,media_file_id,user_key) do update set played=excluded.played, updated_at=excluded.updated_at`,
				itemID, fid, userKey, maxInt(played, 0), now)
		}
	}
	if act == "played" {
		_, _ = udb.Exec("delete from play_progress where item_id=? and user_key=?", itemID, userKey)
		s.homeCachesClear()
	}
	return true
}

func (s *Server) homeCachesClear() {
	s.homeC.Clear()
}

// ---- home / history / favorites ----

func (s *Server) catalogPlayHistory(limit int, userKey string, allowed map[string]bool) map[string]any {
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if userKey == "" {
		userKey = "default"
	}
	hist := s.userQueryMaps(`select item_id, media_file_id, position_ms, last_event, play_count, last_played_at
		from play_history where user_key=? order by last_played_at desc`, userKey)
	ids := make([]int64, 0, len(hist))
	for _, h := range hist {
		ids = append(ids, mapInt64Must(h, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	items := make([]map[string]any, 0, len(hist))
	total, today := 0, 0
	dayStart := time.Now().Truncate(24 * time.Hour).Unix()
	for _, h := range hist {
		it := rowsByID[mapInt64Must(h, "item_id")]
		if it == nil {
			continue
		}
		lib := mapStr(it, "lib")
		if !libAllowed(allowed, lib) {
			continue
		}
		total++
		lp := mapInt64Must(h, "last_played_at")
		if lp >= dayStart {
			today++
		}
		if len(items) >= limit {
			continue
		}
		pub := mapStr(it, "public_id")
		items = append(items, map[string]any{
			"id":             pub,
			"name":           mapStr(it, "title"),
			"num":            mapStr(it, "num"),
			"lib":            lib,
			"poster":         "/api/emby/image?id=" + pub + "&kind=poster",
			"position_ms":    mapInt64Must(h, "position_ms"),
			"last_event":     mapStr(h, "last_event"),
			"play_count":     mapInt64Must(h, "play_count"),
			"last_played_at": lp,
			"path":           mapStr(it, "host_path"),
		})
	}
	return map[string]any{"items": items, "total": total, "today": today}
}

func (s *Server) catalogFavorites(page, size int, term, userKey string, allowed map[string]bool) map[string]any {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 60
	}
	if size > 200 {
		size = 200
	}
	if userKey == "" {
		userKey = "default"
	}
	favs := s.userQueryMaps(`select item_id, updated_at from item_user where user_key=? and favorite=1 order by updated_at desc`, userKey)
	ids := make([]int64, 0, len(favs))
	for _, f := range favs {
		ids = append(ids, mapInt64Must(f, "item_id"))
	}
	rowsByID := s.catItemRowsByIDs(ids)
	needle := strings.ToLower(term)
	type favEntry struct {
		row  map[string]any
		at   int64
		date int64
	}
	matched := make([]favEntry, 0, len(favs))
	seen := map[int64]bool{}
	for _, f := range favs {
		id := mapInt64Must(f, "item_id")
		if seen[id] {
			continue
		}
		it := rowsByID[id]
		if it == nil {
			continue
		}
		if !libAllowed(allowed, mapStr(it, "lib")) {
			continue
		}
		if term != "" {
			if !strings.Contains(strings.ToLower(mapStr(it, "title")), needle) &&
				!strings.Contains(strings.ToLower(mapStr(it, "num")), needle) {
				continue
			}
		}
		seen[id] = true
		matched = append(matched, favEntry{row: it, at: mapInt64Must(f, "updated_at"), date: mapInt64Must(it, "date_created")})
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].at != matched[j].at {
			return matched[i].at > matched[j].at
		}
		return matched[i].date > matched[j].date
	})
	total := len(matched)
	startIdx := (page - 1) * size
	if startIdx > total {
		startIdx = total
	}
	endIdx := startIdx + size
	if endIdx > total {
		endIdx = total
	}
	items := make([]map[string]any, 0, endIdx-startIdx)
	c := s.catUsable()
	for _, m := range matched[startIdx:endIdx] {
		it := c.catalogItemMap(m.row)
		it["favorited_at"] = m.at
		items = append(items, it)
	}
	return map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": ""}
}

func (s *Server) catalogHomeLatest(limit int, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 18
	}
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	scope := "today"
	cutoff := dayStart
	c := s.catUsable()
	if c == nil {
		return map[string]any{"items": []any{}, "ts": float64(now.Unix()), "sid": "", "total": 0, "scope": scope}
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.has_poster=1", "i.date_created>=?"}
	args := []any{cutoff}
	where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
	wq := strings.Join(where, " and ")
	var total int64
	_ = c.db.QueryRow("select count(distinct i.title) from item i join library l on l.id=i.library_id where "+wq, args...).Scan(&total)
	if total == 0 && cutoff == dayStart {
		scope = "week"
		cutoff = dayStart - 6*86400
		args = []any{cutoff}
		where = []string{"i.deleted_at=0", "l.enabled=1", "i.has_poster=1", "i.date_created>=?"}
		where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
		wq = strings.Join(where, " and ")
		_ = c.db.QueryRow("select count(distinct i.title) from item i join library l on l.id=i.library_id where "+wq, args...).Scan(&total)
	}
	rows := s.catQueryMaps(`select i.public_id, i.title, i.num, i.date_created, l.name as lib
		from item i join library l on l.id=i.library_id
		where `+wq+` order by i.date_created desc limit 400`, args...)
	seen := map[string]bool{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "title")
		if nm == "" || seen[nm] {
			continue
		}
		seen[nm] = true
		ts := mapInt64Must(r, "date_created")
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		id := mapStr(r, "public_id")
		items = append(items, map[string]any{
			"id": id, "name": nm, "lib": mapStr(r, "lib"), "date": date, "num": catFirst(mapStr(r, "num"), numOf(nm)),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id),
		})
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": "", "total": total, "scope": scope}
}

func (s *Server) catalogHomeContinue(limit int, userKey string, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 20
	}
	if userKey == "" {
		userKey = "default"
	}
	progress := s.userQueryMaps(`select item_id, media_file_id, position_ms, duration_ms, updated_at
		from play_progress where user_key=? order by updated_at desc, media_file_id desc`, userKey)
	played := map[int64]bool{}
	for _, p := range s.userQueryMaps(`select item_id from item_user where user_key=? and played=1`, userKey) {
		played[mapInt64Must(p, "item_id")] = true
	}
	seen := map[int64]bool{}
	latest := make([]map[string]any, 0, len(progress))
	ids := make([]int64, 0, len(progress))
	for _, r := range progress {
		id := mapInt64Must(r, "item_id")
		if seen[id] {
			continue
		}
		seen[id] = true
		if played[id] {
			continue
		}
		latest = append(latest, r)
		ids = append(ids, id)
	}
	rowsByID := s.catItemRowsByIDs(ids)
	items := []map[string]any{}
	total := 0
	for _, r := range latest {
		it := rowsByID[mapInt64Must(r, "item_id")]
		if it == nil {
			continue
		}
		lib := mapStr(it, "lib")
		if !libAllowed(allowed, lib) {
			continue
		}
		total++
		if len(items) >= limit {
			continue
		}
		pos, dur := mapInt64Must(r, "position_ms"), mapInt64Must(r, "duration_ms")
		pct := 0
		if dur > 0 {
			pct = int(float64(pos) / float64(dur) * 100)
			if pct > 99 {
				pct = 99
			}
			if pct < 0 {
				pct = 0
			}
		}
		id := mapStr(it, "public_id")
		items = append(items, map[string]any{
			"id": id, "name": mapStr(it, "title"), "lib": lib, "num": catFirst(mapStr(it, "num"), numOf(mapStr(it, "title"))),
			"poster": fmt.Sprintf("/api/emby/poster?id=%s&v=2", id), "progress": pct,
			"position_ticks": pos * 10000, "duration_ticks": dur * 10000,
		})
	}
	return map[string]any{"items": items, "ts": float64(time.Now().Unix()), "sid": "", "total": total}
}

func (s *Server) catalogHomeHero(limit int, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 8
	}
	now := time.Now()
	cutoff := now.Add(-7 * 24 * time.Hour).Unix()
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.has_poster=1", "i.date_created>=?"}
	args := []any{cutoff}
	where, args = appendAllowedLibFilter(where, args, "l.name", allowed)
	wq := strings.Join(where, " and ")
	rows := s.catQueryMaps(`select i.public_id, i.title, i.num, i.year, i.runtime, i.overview, i.date_created, l.name as lib,
		exists(select 1 from artwork a where a.item_id=i.id and a.kind='backdrop') as has_backdrop
		from item i join library l on l.id=i.library_id
		where `+wq+` order by i.date_created desc limit 300`, args...)
	seen := map[string]int{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "title")
		if nm == "" {
			continue
		}
		idx, dup := seen[nm]
		if dup && catalogSeasonRank(mapStr(r, "num")) <= catalogSeasonRank(mapStr(items[idx], "num")) {
			continue
		}
		id := mapStr(r, "public_id")
		ts := mapInt64Must(r, "date_created")
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		poster := fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
		bg := poster
		if mapInt64Must(r, "has_backdrop") == 1 {
			bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop&v=2", id)
		}
		it := map[string]any{
			"id": id, "name": nm, "lib": mapStr(r, "lib"), "date": date, "num": catFirst(mapStr(r, "num"), numOf(nm)),
			"poster": poster, "bg": bg, "plot": cleanPlot(mapStr(r, "overview")), "year": mapStr(r, "year"),
			"runtime": mapStr(r, "runtime"), "studio": "", "tags": []string{},
		}
		if dup {
			items[idx] = it
		} else {
			seen[nm] = len(items)
			items = append(items, it)
		}
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": ""}
}

func (s *Server) catalogHomeLibLatest(libname string, limit int, allowed map[string]bool) map[string]any {
	if limit <= 0 {
		limit = 18
	}
	if allowed != nil && !allowed[libname] {
		return map[string]any{"items": []any{}, "lib": libname, "ts": float64(time.Now().Unix()), "sid": ""}
	}
	query := func(requirePoster bool) []map[string]any {
		posterCond := ""
		if requirePoster {
			posterCond = " and i.has_poster=1"
		}
		return s.catQueryMaps(`select i.public_id, i.title, i.num, i.date_created, i.has_poster,
			exists(select 1 from artwork a where a.item_id=i.id and a.kind='backdrop') as has_backdrop
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1`+posterCond+` and l.name=? order by i.date_created desc limit 120`, libname)
	}
	rows := query(true)
	if len(rows) == 0 {
		rows = query(false)
	}
	seen := map[string]int{}
	items := []map[string]any{}
	for _, r := range rows {
		nm := mapStr(r, "title")
		if nm == "" {
			continue
		}
		idx, dup := seen[nm]
		if dup && catalogSeasonRank(mapStr(r, "num")) <= catalogSeasonRank(mapStr(items[idx], "num")) {
			continue
		}
		id := mapStr(r, "public_id")
		ts := mapInt64Must(r, "date_created")
		date := ""
		if ts > 0 {
			date = time.Unix(ts, 0).Format("2006-01-02")
		}
		poster := ""
		if mapInt64Must(r, "has_poster") == 1 {
			poster = fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
		}
		bg := poster
		if mapInt64Must(r, "has_backdrop") == 1 {
			bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop&v=2", id)
		}
		it := map[string]any{
			"id": id, "name": nm, "lib": libname, "date": date, "num": catFirst(mapStr(r, "num"), numOf(nm)),
			"poster": poster, "bg": bg,
		}
		if dup {
			items[idx] = it
		} else {
			seen[nm] = len(items)
			items = append(items, it)
		}
		if len(items) >= limit {
			break
		}
	}
	return map[string]any{"items": items, "lib": libname, "ts": float64(time.Now().Unix()), "sid": ""}
}

// ---- shots ----

func (s *Server) catalogShotFiles(pub string) []string {
	it := s.catItemByPublic(pub)
	if it == nil {
		return nil
	}
	files := s.catQueryMaps("select host_path from media_file where item_id=? order by is_primary desc, id limit 1", mapInt64Must(it, "id"))
	if len(files) == 0 {
		return nil
	}
	folder := filepath.Dir(mapStr(files[0], "host_path"))
	parent := filepath.Dir(folder)
	// 剧集条目的媒体文件常在 Season 子目录：只取剧集根目录的 fanart/backdrop，
	// 不把每集缩略图（S01E01-thumb.jpg）全当成剧照。
	if mapInt64Must(it, "season_no") > 0 && isSeasonFolderName(filepath.Base(folder)) && parent != folder && dirExists(parent) {
		folder = parent
		parent = filepath.Dir(folder)
	}
	dirs := []string{folder}
	if parent != folder && dirExists(parent) {
		if fileExists(filepath.Join(parent, "tvshow.nfo")) || fileExists(filepath.Join(parent, "fanart.jpg")) {
			dirs = append(dirs, parent)
		}
	}
	// Emby 风格额外剧照目录（extrafanart 等）：里面的图片全部当作剧照。
	extra := []string{"extrafanart", "backdrops", "stills", "screenshots", "extrathumbs", "thumbs"}
	extraDirs := map[string]bool{}
	for _, base := range []string{folder, parent} {
		if base == "" {
			continue
		}
		for _, sub := range extra {
			d := filepath.Join(base, sub)
			if dirExists(d) && !extraDirs[d] {
				extraDirs[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	out := []string{}
	seen := map[[20]byte]bool{}
	for _, dir := range dirs {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		names := []string{}
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			lf := strings.ToLower(e.Name())
			if !(strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")) {
				continue
			}
			if extraDirs[dir] {
				names = append(names, e.Name())
				continue
			}
			for _, k := range []string{"fanart", "backdrop", "thumb", "shot", "still", "scene", "screenshot"} {
				if strings.Contains(lf, k) {
					names = append(names, e.Name())
					break
				}
			}
		}
		sort.Strings(names)
		for _, n := range names {
			full := filepath.Join(dir, n)
			if h, ok := fileSHA1(full); ok {
				if seen[h] {
					continue // 跳过内容完全相同的重复剧照（如 poster/fanart/thumb 同一张图）
				}
				seen[h] = true
			}
			out = append(out, full)
		}
	}
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func fileSHA1(path string) ([20]byte, bool) {
	var sum [20]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, false
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, false
	}
	copy(sum[:], h.Sum(nil))
	return sum, true
}

const shotFrameCount = 4

func (s *Server) shotGenSlot() func() {
	s.shotGenMu.Lock()
	if s.shotGenSem == nil {
		s.shotGenSem = make(chan struct{}, 2)
	}
	sem := s.shotGenSem
	s.shotGenMu.Unlock()
	sem <- struct{}{}
	return func() { <-sem }
}

// catalogShotFrameFile returns a cached video-frame still for pub at slot k,
// extracting it with ffmpeg on first use. Returns "" when unavailable.
func (s *Server) catalogShotFrameFile(pub string, k int) string {
	if pub == "" || k < 0 || k >= shotFrameCount {
		return ""
	}
	base := s.cfg.DataDir
	if base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "shots")
	cache := filepath.Join(dir, fmt.Sprintf("%s_%d.jpg", pub, k))
	if st, err := os.Stat(cache); err == nil && st.Size() > 0 {
		return cache
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return ""
	}
	files := s.catQueryMaps("select id, host_path from media_file where item_id=? order by is_primary desc, id limit 1", mapInt64Must(it, "id"))
	if len(files) == 0 {
		return ""
	}
	fid := mapInt64Must(files[0], "id")
	hp := mapStr(files[0], "host_path")
	if hp == "" || !fileExists(hp) {
		return ""
	}
	input := hp
	isStrm := strings.HasSuffix(strings.ToLower(hp), ".strm")
	if isStrm {
		input = readStrm(hp)
		if input == "" {
			return ""
		}
	}
	info := s.mediaProbeCached(fid, hp)
	if isStrm {
		info = s.mediaProbeStrmCached(fid, hp)
	}
	if info.DurationMs <= 0 {
		return ""
	}
	sec := float64(info.DurationMs) / 1000.0 * float64(k+1) / float64(shotFrameCount+1)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return ""
	}
	release := s.shotGenSlot()
	defer release()
	if st, err := os.Stat(cache); err == nil && st.Size() > 0 {
		return cache
	}
	tmp := fmt.Sprintf("%s.tmp%d.jpg", cache, time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegBin(), "-hide_banner", "-loglevel", "error",
		"-ss", strconv.FormatFloat(sec, 'f', 3, 64), "-i", input,
		"-frames:v", "1", "-vf", "scale=960:-2", "-q:v", "4", "-y", tmp)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	if st, err := os.Stat(tmp); err != nil || st.Size() == 0 {
		_ = os.Remove(tmp)
		return ""
	}
	if err := os.Rename(tmp, cache); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	return cache
}

// ---- handlers ----

func (s *Server) handleCatalogSubtitle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub := q.Get("id")
	file := q.Get("file")
	fidStr := q.Get("fid")
	if pub == "" || file == "" {
		writeErr(w, 400, "missing id or file")
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	var fid int64
	if fidStr != "" {
		fid, _ = strconv.ParseInt(fidStr, 10, 64)
	}
	rows := s.catQueryMaps("select s.rel_path, mf.host_path from subtitle s join media_file mf on mf.id=s.media_file_id where mf.item_id=(select id from item where public_id=?) and s.rel_path=? limit 1", pub, file)
	if len(rows) == 0 && fid > 0 {
		rows = s.catQueryMaps("select s.rel_path, mf.host_path from subtitle s join media_file mf on mf.id=s.media_file_id where s.media_file_id=? and s.rel_path=? and mf.item_id=(select id from item where public_id=?) limit 1", fid, file, pub)
	}
	if len(rows) == 0 {
		writeText(w, 404, "not found")
		return
	}
	hp := mapStr(rows[0], "host_path")
	subPath := filepath.Join(filepath.Dir(hp), file)
	vtt, err := subtitleToVTT(subPath)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(vtt)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(vtt)
	}
}

func (s *Server) handleCatalogPoster(w http.ResponseWriter, r *http.Request, pub, fidStr string) {
	var fid int64
	if fidStr != "" {
		fid, _ = strconv.ParseInt(fidStr, 10, 64)
	}
	p := ""
	if fid > 0 {
		p = s.catArtworkPathFile(pub, "poster", fid)
	}
	if p == "" {
		p = s.catArtworkPath(pub, "poster")
	}
	if p == "" || !fileExists(p) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, p)
}

func (s *Server) handleCatalogImage(w http.ResponseWriter, r *http.Request, pub, kind string) {
	if kind == "" {
		kind = "backdrop"
	}
	p := s.catArtworkPath(pub, kind)
	if p == "" || !fileExists(p) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, p)
}

func (s *Server) handleCatalogShots(w http.ResponseWriter, r *http.Request) {
	pub := r.URL.Query().Get("id")
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	files := s.catalogShotFiles(pub)
	items := []map[string]any{}
	for i, p := range files {
		items = append(items, map[string]any{"file": filepath.Base(p), "url": fmt.Sprintf("/api/emby/shot?id=%s&n=%d", urlQ(pub), i)})
	}
	it := s.catItemByPublic(pub)
	if it != nil && mapInt64Must(it, "season_no") == 0 && len(files) < shotFrameCount {
		for k := 0; k < shotFrameCount; k++ {
			items = append(items, map[string]any{
				"file":  fmt.Sprintf("frame-%d.jpg", k+1),
				"url":   fmt.Sprintf("/api/emby/shot?id=%s&n=%d", urlQ(pub), len(files)+k),
				"frame": true,
			})
		}
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleCatalogShot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if s.denyItemAccess(w, r, q.Get("id"), false) {
		return
	}
	pub := q.Get("id")
	files := s.catalogShotFiles(pub)
	n, _ := strconv.Atoi(q.Get("n"))
	if n >= 0 && n < len(files) {
		s.serveFile(w, r, files[n])
		return
	}
	if n >= len(files) && n < len(files)+shotFrameCount {
		if p := s.catalogShotFrameFile(pub, n-len(files)); p != "" {
			s.serveFile(w, r, p)
			return
		}
	}
	writeText(w, 404, "not found")
}

func (s *Server) handleCatalogActor(w http.ResponseWriter, r *http.Request) {
	pub := r.URL.Query().Get("id")
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		writeErr(w, 404, "item not found")
		return
	}
	writeJSON(w, 200, map[string]any{"name": "", "actor": "", "url": "", "actors": jsonStrArr(mapStr(it, "actors"))})
}

// handleCatalogStream resolves a catalog/emby item to its playable URL and redirects.
func (s *Server) handleCatalogStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub := q.Get("id")
	ver := q.Get("ver")
	if pub == "" {
		writeErr(w, 400, "bad id")
		return
	}
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	hp := s.catalogStreamHostFile(pub, ver)
	if hp == "" {
		writeErr(w, 404, "item not found")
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

func (s *Server) catalogStreamHostFile(pub, ver string) string {
	hp := ""
	if s.catUsable() != nil {
		hp = s.catHostFile(pub, ver)
	}
	if hp == "" {
		row := s.itemRow(pub)
		if row != nil {
			hp = s.mediaHostFile(mapStr(row, "Path"))
			if ver != "" {
				cand := filepath.Join(filepath.Dir(hp), filepath.Base(ver))
				if fileExists(cand) {
					hp = cand
				}
			}
		}
	}
	return hp
}

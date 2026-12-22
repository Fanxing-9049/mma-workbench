package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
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

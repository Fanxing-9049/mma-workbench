package server

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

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

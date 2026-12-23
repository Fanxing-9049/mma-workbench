package server

import (
	"encoding/json"
	"fmt"
	"mma/internal/catalog"
	"mma/internal/nfo"
	"path/filepath"
	"time"
)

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
	partMode := false
	if !episodeMode && len(files) > 1 {
		partMode = true
		for _, f := range files {
			if _, ok := catalog.PartInfo(mapStr(f, "rel_path")); !ok {
				partMode = false
				break
			}
		}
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
		if partMode {
			if n, ok := catalog.PartInfo(mapStr(f, "rel_path")); ok {
				v["part"] = n
				// Internal routing fields only; the UI shows cd1/cd2 labels
				// and must not render SxxExx episode codes for parts.
				v["season"] = 1
				v["episode"] = n
			}
		}
		if episodeMode {
			se, ep, _ := catalog.EpisodeInfoOrPart(mapStr(f, "rel_path"))
			if hasItemSeason && se > 0 {
				se = itemSeason
			}
			v["season"] = se
			v["episode"] = ep
			v["episode_code"] = fmt.Sprintf("S%02dE%02d", se, ep)
			// Per-episode metadata is indexed from the scraped sibling
			// "<stem>.nfo" during scan; fall back to reading it on demand for
			// rows not backfilled yet.
			title, plot := mapStr(f, "ep_title"), mapStr(f, "ep_plot")
			if title == "" && plot == "" {
				title, plot = nfo.EpisodeMeta(host)
			}
			v["episode_title"] = title
			v["plot"] = plot
		}
		versions = append(versions, v)
	}
	poster := itemPoster
	backdrop := ""
	if len(s.catQueryMaps("select 1 from artwork where item_id=? and kind='backdrop' limit 1", itemID)) > 0 || s.scrapeArtworkPath(pub, "backdrop") != "" {
		backdrop = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop", pub)
	}
	tmdbScraped := false
	tmdbID := int64(0)
	if rows := s.catQueryMaps("select tmdb_id from item_override where item_id=? limit 1", itemID); len(rows) > 0 {
		tmdbScraped = true
		tmdbID = mapInt64Must(rows[0], "tmdb_id")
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
		"has_nfo": mapInt64Must(it, "nfo_mtime") > 0 || mapInt64Must(it, "has_overview") > 0, "has_poster": mapInt64Must(it, "has_poster") > 0, "has_overview": mapInt64Must(it, "has_overview") > 0, "tmdb_scraped": tmdbScraped, "tmdb_id": tmdbID, "width": width, "height": height, "duration_ms": durationMs,
		"original": mapStr(it, "original"), "series": mapStr(it, "series"), "label": mapStr(it, "label"), "publisher": mapStr(it, "publisher"),
		"size": size, "versions": versions, "episode_mode": episodeMode, "part_mode": partMode,
		"favorite": fav == 1, "played": played == 1,
	}
	eligible, info, linked := s.mdcItemState(it)
	applyMdcState(out, eligible, info, linked)
	wel, winfo, wmatched := s.westernItemState(it)
	applyWesternState(out, wel, winfo, wmatched)
	return out
}

func jsonStrArr(s string) []string {
	out := []string{}
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

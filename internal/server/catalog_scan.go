package server

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	catEpisodeRe   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,3})[ ._-]*e(\d{1,4})(?:[^0-9]|$)`)
	catEpisodeOnly = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])ep?[ ._-]*(\d{1,4})(?:[^0-9]|$)`)
	catEpisodeCnRe = regexp.MustCompile(`第\s*(\d{1,4})\s*集`)
)

func isCatalogExtraDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "trailer", "trailers", "extra", "extras", "sample", "samples", "featurette", "featurettes", "bonus", "behind the scenes":
		return true
	}
	return false
}

func isSeasonFolderName(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "specials" || l == "special" {
		return true
	}
	if strings.HasPrefix(l, "season") {
		rest := strings.TrimSpace(strings.TrimPrefix(l, "season"))
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i > 0 {
			return true
		}
	}
	if len(l) >= 2 && l[0] == 's' && isDigits(l[1:]) {
		return true
	}
	return false
}

func isSubtitleFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".srt", ".ass", ".ssa", ".vtt":
		return true
	}
	return false
}

func subLangOf(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "zh") || strings.Contains(l, "chs") || strings.Contains(l, "cht") || strings.Contains(l, "chi") || strings.Contains(l, "sc") || strings.Contains(l, "tc") || strings.Contains(l, "中") || strings.Contains(l, "简") || strings.Contains(l, "繁"):
		return "zh"
	case strings.Contains(l, "en") || strings.Contains(l, "eng") || strings.Contains(l, "英"):
		return "en"
	case strings.Contains(l, "ja") || strings.Contains(l, "jp") || strings.Contains(l, "jpn") || strings.Contains(l, "日"):
		return "ja"
	}
	return "zh"
}

func subLabelOf(stem, subName string) string {
	s := strings.TrimSuffix(subName, filepath.Ext(subName))
	low := strings.ToLower(s)
	base := strings.ToLower(stem)
	suffix := low
	if strings.HasPrefix(low, base) {
		suffix = strings.TrimLeft(low[len(base):], " ._-")
	}
	switch {
	case suffix == "":
		return "外挂字幕"
	case strings.Contains(suffix, "chs") || strings.Contains(suffix, "sc") || strings.Contains(suffix, "简"):
		return "简体中文"
	case strings.Contains(suffix, "cht") || strings.Contains(suffix, "tc") || strings.Contains(suffix, "繁"):
		return "繁体中文"
	case strings.Contains(suffix, "zh") || strings.Contains(suffix, "chi") || strings.Contains(suffix, "中"):
		return "中文"
	case strings.Contains(suffix, "eng") || strings.Contains(suffix, "en") || strings.Contains(suffix, "英"):
		return "English"
	case strings.Contains(suffix, "jpn") || strings.Contains(suffix, "jp") || strings.Contains(suffix, "ja") || strings.Contains(suffix, "日"):
		return "日本語"
	}
	if len(suffix) > 16 {
		suffix = suffix[:16]
	}
	return "外挂字幕 · " + suffix
}

type catalogSubFile struct {
	Name  string
	Label string
	Lang  string
	Path  string
}

// catalogListSubs returns external subtitle files belonging to videoPath.
func catalogListSubs(videoPath string) []catalogSubFile {
	dir := filepath.Dir(videoPath)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	stem := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	lowStem := strings.ToLower(stem)
	videoStems := []string{}
	subs := []catalogSubFile{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		nm := e.Name()
		if hasVideoExt(nm) {
			videoStems = append(videoStems, strings.ToLower(strings.TrimSuffix(nm, filepath.Ext(nm))))
			continue
		}
		if !isSubtitleFile(nm) {
			continue
		}
		st, err := e.Info()
		if err != nil || st.Size() == 0 {
			continue
		}
		subs = append(subs, catalogSubFile{
			Name: nm, Path: filepath.Join(dir, nm),
			Lang: subLangOf(nm), Label: subLabelOf(stem, nm),
		})
	}
	out := []catalogSubFile{}
	for _, s := range subs {
		ss := strings.ToLower(strings.TrimSuffix(s.Name, filepath.Ext(s.Name)))
		best := ""
		for _, vs := range videoStems {
			if ss == vs || strings.HasPrefix(ss, vs) {
				if len(vs) > len(best) {
					best = vs
				}
			}
		}
		if best == lowStem || strings.HasPrefix(ss, lowStem) && best == "" {
			out = append(out, s)
		}
	}
	return out
}

func findNfoFile(folder string) string {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".nfo") {
			return filepath.Join(folder, e.Name())
		}
	}
	return ""
}

func parsePremiereValue(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		s := strings.TrimSpace(x)
		if s == "" || s == "0000-00-00" {
			return 0
		}
		for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02 15:04:05"} {
			if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
				return t.Unix()
			}
		}
	}
	return 0
}

// scanLibrary walks one library root and upserts every folder that directly
// contains video files. Unchanged folders are skipped unless force is true.
// scanStopped reports whether the server is shutting down; scans bail out at
// folder boundaries instead of hammering a closed database.
func (c *Catalog) scanStopped() bool {
	if c == nil || c.stopCh == nil {
		return false
	}
	select {
	case <-c.stopCh:
		return true
	default:
		return false
	}
}

func (c *Catalog) stopScans() {
	if c == nil {
		return
	}
	c.stopOnce.Do(func() {
		if c.stopCh != nil {
			close(c.stopCh)
		}
	})
}

func (c *Catalog) scanLibrary(lib Library, force bool) {
	if c == nil || c.db == nil {
		return
	}
	root := c.s.resolveHostPath(lib.Path)
	if root == "" || !dirExists(root) {
		return
	}
	root = filepath.Clean(root)
	c.scanMu.Lock()
	defer c.scanMu.Unlock()
	libID := c.syncLibraryRow(lib)
	if libID == 0 {
		return
	}
	start := time.Now()
	c.statusMu.Lock()
	c.scanning = true
	c.scanLib = lib.Name
	c.scannedDirs = 0
	c.scannedItems = 0
	c.lastScanErr = ""
	c.statusMu.Unlock()
	c.s.sseBroadcast("scan", map[string]any{"action": "start", "lib": lib.Name, "ts": start.Unix()})
	c.s.emit("info", "scan", "scan.start", "开始扫描媒体库: "+lib.Name, map[string]any{"lib": lib.Name})
	defer func() {
		dur := time.Since(start).Milliseconds()
		c.statusMu.Lock()
		c.scanning = false
		c.scanLib = ""
		c.lastScanAt = time.Now().Unix()
		c.lastScanDur = dur
		items := c.scannedItems
		scanErr := c.lastScanErr
		c.statusMu.Unlock()
		c.s.sseBroadcast("scan", map[string]any{"action": "done", "lib": lib.Name, "items": items, "ms": dur, "ts": time.Now().Unix()})
		lvl := "info"
		if scanErr != "" {
			lvl = "warn"
		}
		msg := fmt.Sprintf("扫描完成: %s (%d items, %s)", lib.Name, items, time.Duration(dur)*time.Millisecond)
		if scanErr != "" {
			msg = fmt.Sprintf("扫描完成但有告警: %s (%d items, %s): %s", lib.Name, items, time.Duration(dur)*time.Millisecond, scanErr)
		}
		c.s.emit(lvl, "scan", "scan.done", msg, map[string]any{"lib": lib.Name, "items": items, "ms": dur, "error": scanErr})
		log.Printf("[catalog] scan %s done in %s (%d items)", lib.Name, time.Duration(dur)*time.Millisecond, items)
	}()

	baseDepth := strings.Count(filepath.ToSlash(root), "/")
	seen := map[string]bool{}
	var changed bool
	filepath.Walk(root, func(dirpath string, info os.FileInfo, err error) error {
		if c.scanStopped() {
			return filepath.SkipAll
		}
		if err != nil || info == nil || !info.IsDir() {
			return nil
		}
		if dirpath != root {
			base := filepath.Base(dirpath)
			if strings.HasPrefix(base, ".") || isCatalogExtraDir(base) {
				return filepath.SkipDir
			}
		}
		depth := strings.Count(filepath.ToSlash(dirpath), "/") - baseDepth
		if depth > 4 {
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(root, dirpath)
		if rerr != nil {
			return nil
		}
		if rel == "" {
			rel = "."
		}
		rel = filepath.ToSlash(rel)
		if !dirHasVideo(dirpath) {
			return nil
		}
		seen[rel] = true
		c.statusMu.Lock()
		c.scannedDirs++
		c.statusMu.Unlock()
		if !force && c.scanDirUnchanged(libID, rel, info.ModTime().Unix()) {
			return nil
		}
		if _, err := c.indexFolder(lib, libID, root, dirpath, rel, force, false); err != nil {
			log.Printf("[catalog] index %s: %v", dirpath, err)
		} else {
			changed = true
		}
		return nil
	})
	if c.scanStopped() {
		log.Printf("[catalog] scan %s aborted: server closing", lib.Name)
		return
	}
	if len(seen) == 0 {
		// An empty root usually means an unmounted disk or a broken mount
		// rather than an intentional wipe. Keep existing rows instead of
		// soft-deleting the whole library; a watcher event still handles
		// individual folder removals.
		var active int
		_ = c.db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&active)
		if active > 0 {
			msg := fmt.Sprintf("empty scan skipped: 0 folders found, %d active items kept", active)
			c.statusMu.Lock()
			c.lastScanErr = msg
			c.statusMu.Unlock()
			log.Printf("[catalog] %s (%s)", msg, lib.Name)
			c.s.emit("warn", "scan", "scan.empty", msg, map[string]any{"lib": lib.Name, "active": active})
			c.updateLibStat(libID)
			return
		}
	}
	if n := c.reconcileMissing(libID, seen); n > 0 {
		changed = true
	}
	c.updateLibStat(libID)
	if changed {
		c.ftsRebuildLibrary(libID)
	}
}

// scanFolder reindexes one folder (used by the watcher). If the folder no
// longer exists its indexed subtree is soft-deleted.
func (c *Catalog) scanFolder(lib Library, folder string, force bool) {
	if c == nil || c.db == nil {
		return
	}
	root := filepath.Clean(c.s.resolveHostPath(lib.Path))
	folder = filepath.Clean(folder)
	if root == "" || !(folder == root || strings.HasPrefix(folder, root+string(filepath.Separator))) {
		return
	}
	c.scanMu.Lock()
	defer c.scanMu.Unlock()
	libID := c.syncLibraryRow(lib)
	if libID == 0 {
		return
	}
	if !dirExists(folder) {
		c.softDeleteFolder(lib, libID, root, folder)
		c.updateLibStat(libID)
		return
	}
	rel, err := filepath.Rel(root, folder)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	rel = filepath.ToSlash(rel)
	if rel == "" {
		rel = "."
	}
	if dirHasVideo(folder) {
		if _, err := c.indexFolder(lib, libID, root, folder, rel, true, true); err != nil {
			log.Printf("[catalog] reindex %s: %v", folder, err)
		}
		c.updateLibStat(libID)
		return
	}
	// A parent directory may have changed without holding videos itself:
	// scan its subtree up to depth 3 and reconcile removed folders.
	baseDepth := strings.Count(filepath.ToSlash(folder), "/")
	seen := map[string]bool{}
	changed := false
	filepath.Walk(folder, func(dirpath string, info os.FileInfo, werr error) error {
		if c.scanStopped() {
			return filepath.SkipAll
		}
		if werr != nil || info == nil || !info.IsDir() {
			return nil
		}
		if dirpath != folder {
			base := filepath.Base(dirpath)
			if strings.HasPrefix(base, ".") || isCatalogExtraDir(base) {
				return filepath.SkipDir
			}
		}
		if strings.Count(filepath.ToSlash(dirpath), "/")-baseDepth > 3 {
			return filepath.SkipDir
		}
		if !dirHasVideo(dirpath) {
			return nil
		}
		r, e := filepath.Rel(root, dirpath)
		if e != nil {
			return nil
		}
		r = filepath.ToSlash(r)
		if r == "" {
			r = "."
		}
		seen[r] = true
		if _, e := c.indexFolder(lib, libID, root, dirpath, r, force, true); e == nil {
			changed = true
		}
		return nil
	})
	if c.scanStopped() {
		return
	}
	if len(seen) == 0 {
		c.softDeleteFolder(lib, libID, root, folder)
	} else {
		c.reconcileMissingPrefix(libID, rel, seen)
	}
	if changed {
		c.ftsRebuildLibrary(libID)
	}
	c.updateLibStat(libID)
}

func (c *Catalog) scanDirUnchanged(libID int64, relDir string, dirMtime int64) bool {
	var m int64
	if err := c.db.QueryRow("select dir_mtime from scan_dir where library_id=? and rel_dir=?", libID, relDir).Scan(&m); err != nil || m != dirMtime {
		return false
	}
	var n int
	if err := c.db.QueryRow("select count(*) from item i where i.library_id=? and i.deleted_at=0 and i.rel_dir=? and exists(select 1 from media_file mf where mf.item_id=i.id)", libID, relDir).Scan(&n); err != nil || n == 0 {
		return false
	}
	return true
}

func (c *Catalog) indexFolder(lib Library, libID int64, root, folder, relDir string, force, emit bool) (bool, error) {
	ents, err := os.ReadDir(folder)
	if err != nil {
		return false, err
	}
	names := []string{}
	videos := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
		if hasVideoExt(e.Name()) {
			videos = append(videos, e.Name())
		}
	}
	if len(videos) == 0 {
		return false, nil
	}
	sort.Strings(videos)
	base := filepath.Base(folder)
	metaDir := folder
	metaNames := names
	if isSeasonFolderName(base) {
		parent := filepath.Dir(folder)
		if parent != folder && dirExists(parent) && strings.HasPrefix(filepath.Clean(parent), filepath.Clean(root)) {
			if pents, e := os.ReadDir(parent); e == nil {
				pn := []string{}
				for _, pe := range pents {
					if !pe.IsDir() {
						pn = append(pn, pe.Name())
					}
				}
				metaDir = parent
				metaNames = pn
			}
		}
	}
	nfo := nfoFull(metaDir)
	nfoPath := findNfoFile(metaDir)
	title := strings.TrimSpace(mapStr(nfo, "title"))
	if title == "" {
		if isSeasonFolderName(base) {
			title = filepath.Base(metaDir)
		} else {
			title = base
		}
	}
	num := strings.TrimSpace(mapStr(nfo, "num"))
	if num == "" {
		num = base
	}
	ov := strings.TrimSpace(mapStr(nfo, "plot"))
	if ov == "" {
		ov = strings.TrimSpace(mapStr(nfo, "outline"))
	}
	ov = cleanPlot(ov)
	posterPath := findPoster(metaDir, metaNames)
	backdropPath := findArt(metaDir, []string{"fanart", "backdrop", "thumb"})
	hasPoster := 0
	if posterPath != "" {
		hasPoster = 1
	}
	hasOv := 0
	if ov != "" {
		hasOv = 1
	}
	var year int64
	if y := strings.TrimSpace(mapStr(nfo, "year")); isDigits(y) {
		year, _ = strconv.ParseInt(y, 10, 64)
	}
	premiere := parsePremiereValue(nfo["premiered"])
	var nfoMtime int64
	if nfoPath != "" {
		if st, e := os.Stat(nfoPath); e == nil {
			nfoMtime = st.ModTime().Unix()
		}
	}
	var newest int64
	for _, v := range videos {
		if st, e := os.Stat(filepath.Join(folder, v)); e == nil && st.ModTime().Unix() > newest {
			newest = st.ModTime().Unix()
		}
	}
	if newest == 0 {
		newest = time.Now().Unix()
	}
	var dirMtime int64
	if st, e := os.Stat(folder); e == nil {
		dirMtime = st.ModTime().Unix()
	}
	now := time.Now().Unix()
	tags := jsonStringArray(nfoStrings(nfo, "tags"))
	genres := jsonStringArray(nfoStrings(nfo, "genres"))
	actors := jsonStringArray(nfoStrings(nfo, "actors"))
	itemSeason := 0
	if se, ok := catalogFolderSeason(filepath.ToSlash(relDir) + "/x"); ok {
		itemSeason = se
	}
	seriesKey := catalogSeriesKeyForItem(title, relDir)

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	tx, err := c.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var itemID int64
	var existingPub string
	var existingCreated, existingDeleted int64
	err = tx.QueryRow("select id,public_id,date_created,deleted_at from item where library_id=? and rel_dir=?", libID, relDir).Scan(&itemID, &existingPub, &existingCreated, &existingDeleted)
	isNew := err == sql.ErrNoRows
	if err != nil && !isNew {
		return false, err
	}
	dateCreated := newest
	if !isNew && existingCreated > 0 {
		dateCreated = existingCreated
	}
	pubID := existingPub
	if isNew || pubID == "" {
		pubID = catalogHashID(lib.Name, relDir)
	}
	if isNew {
		err = tx.QueryRow(`insert into item(public_id,library_id,rel_dir,title,sort_title,num,year,premiere_date,studio,runtime,overview,tags,genres,actors,original,series,series_key,season_no,episode_no,label,publisher,date_created,updated_at,nfo_mtime,has_poster,has_overview,deleted_at)
			values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0) returning id`,
			pubID, libID, relDir, title, title, num, year, premiere, mapStr(nfo, "studio"), mapStr(nfo, "runtime"), ov,
			tags, genres, actors, mapStr(nfo, "original"), mapStr(nfo, "series"), seriesKey, itemSeason, 0, mapStr(nfo, "label"), mapStr(nfo, "publisher"),
			dateCreated, now, nfoMtime, hasPoster, hasOv).Scan(&itemID)
	} else {
		_, err = tx.Exec(`update item set title=?,sort_title=?,num=?,year=?,premiere_date=?,studio=?,runtime=?,overview=?,tags=?,genres=?,actors=?,original=?,series=?,series_key=?,season_no=?,label=?,publisher=?,updated_at=?,nfo_mtime=?,has_poster=?,has_overview=?,poster_ver=poster_ver+1,deleted_at=0 where id=?`,
			title, title, num, year, premiere, mapStr(nfo, "studio"), mapStr(nfo, "runtime"), ov,
			tags, genres, actors, mapStr(nfo, "original"), mapStr(nfo, "series"), seriesKey, itemSeason, mapStr(nfo, "label"), mapStr(nfo, "publisher"),
			now, nfoMtime, hasPoster, hasOv, itemID)
	}
	if err != nil {
		return false, err
	}
	oldFileCount := 0
	_ = tx.QueryRow("select count(*) from media_file where item_id=?", itemID).Scan(&oldFileCount)

	oldByRel := map[string]int64{}
	if rows, e := tx.Query("select id,rel_path from media_file where item_id=?", itemID); e == nil {
		for rows.Next() {
			var id int64
			var rel string
			if rows.Scan(&id, &rel) == nil {
				oldByRel[filepath.ToSlash(rel)] = id
			}
		}
		rows.Close()
	}
	keepFiles := map[string]bool{}
	for i, v := range videos {
		relKey := filepath.ToSlash(v)
		keepFiles[relKey] = true
		hostPath := filepath.Join(folder, v)
		st, _ := os.Stat(hostPath)
		var sz, mt int64
		if st != nil {
			sz = st.Size()
			mt = st.ModTime().Unix()
		}
		kind := "local"
		strmURL := ""
		if strings.HasSuffix(strings.ToLower(v), ".strm") {
			kind = "strm"
			strmURL = readStrm(hostPath)
		}
		isPrimary := 0
		if i == 0 {
			isPrimary = 1
		}
		subs := catalogListSubs(hostPath)
		hasSub := 0
		if len(subs) > 0 {
			hasSub = 1
		}
		container := strings.TrimPrefix(filepath.Ext(v), ".")
		epSeason, epNo := itemSeason, 0
		if se, ep, ok := catalogEpisodeInfoLoose(filepath.ToSlash(filepath.Join(relDir, v))); ok {
			epSeason, epNo = se, ep
			if itemSeason > 0 {
				epSeason = itemSeason
			}
		}
		mid := oldByRel[relKey]
		if mid == 0 {
			// A file path can exist on a soft-deleted item; clean it up so the
			// unique host_path index does not silently drop the new row.
			var existingFileID, existingItemID, existingDel int64
			if e := tx.QueryRow(`select mf.id, mf.item_id, coalesce(i.deleted_at,0) from media_file mf left join item i on i.id=mf.item_id where mf.host_path=? limit 1`, hostPath).Scan(&existingFileID, &existingItemID, &existingDel); e == nil {
				if existingItemID == itemID {
					mid = existingFileID
				} else if existingDel > 0 {
					_, _ = tx.Exec("delete from media_probe where media_file_id=?", existingFileID)
					_, _ = tx.Exec("delete from subtitle where media_file_id=?", existingFileID)
					_, _ = tx.Exec("delete from media_file where id=?", existingFileID)
				} else {
					continue
				}
			}
		}
		if mid > 0 {
			if _, e := tx.Exec(`update media_file set rel_path=?,host_path=?,kind=?,size=?,mtime=?,container=?,version_label=?,season_no=?,episode_no=?,is_primary=?,has_sub=?,strm_url=? where id=?`,
				v, hostPath, kind, sz, mt, container, verLabel(v, 0, 0), epSeason, epNo, isPrimary, hasSub, strmURL, mid); e != nil {
				log.Printf("[catalog] update media_file %s: %v", hostPath, e)
				continue
			}
			_, _ = tx.Exec("delete from media_probe where media_file_id=? and probed_mtime<>?", mid, mt)
			_, _ = tx.Exec("delete from subtitle where media_file_id=?", mid)
		} else {
			if e := tx.QueryRow(`insert into media_file(item_id,rel_path,host_path,kind,size,mtime,container,version_label,season_no,episode_no,is_primary,has_sub,strm_url)
				values(?,?,?,?,?,?,?,?,?,?,?,?,?) returning id`, itemID, v, hostPath, kind, sz, mt, container, verLabel(v, 0, 0), epSeason, epNo, isPrimary, hasSub, strmURL).Scan(&mid); e != nil {
				log.Printf("[catalog] insert media_file %s: %v", hostPath, e)
				continue
			}
		}
		for _, s := range subs {
			var smt int64
			if st, e := os.Stat(s.Path); e == nil {
				smt = st.ModTime().Unix()
			}
			_, _ = tx.Exec(`insert into subtitle(media_file_id,rel_path,lang,label,format,mtime) values(?,?,?,?,?,?)
				on conflict(media_file_id,rel_path) do update set lang=excluded.lang,label=excluded.label,format=excluded.format,mtime=excluded.mtime`,
				mid, s.Name, s.Lang, s.Label, strings.TrimPrefix(filepath.Ext(s.Name), "."), smt)
		}
	}
	// Remove media_file rows that no longer exist in this folder.
	for rel, mid := range oldByRel {
		if keepFiles[rel] {
			continue
		}
		_, _ = tx.Exec("delete from media_probe where media_file_id=?", mid)
		_, _ = tx.Exec("delete from subtitle where media_file_id=?", mid)
		_, _ = tx.Exec("delete from media_file where id=?", mid)
	}
	// Artwork rows are cheap to rebuild.
	_, _ = tx.Exec("delete from artwork where item_id=?", itemID)
	for _, art := range []struct{ kind, path string }{{"poster", posterPath}, {"backdrop", backdropPath}} {
		if art.path == "" {
			continue
		}
		rel := filepath.Base(art.path)
		if r, e := filepath.Rel(folder, art.path); e == nil {
			rel = filepath.ToSlash(r)
		}
		var mt int64
		if st, e := os.Stat(art.path); e == nil {
			mt = st.ModTime().Unix()
		}
		_, _ = tx.Exec("insert or ignore into artwork(item_id,kind,rel_path,mtime) values(?,?,?,?)", itemID, art.kind, rel, mt)
	}
	if !isNew {
		_, _ = tx.Exec("delete from item_fts where rowid=?", itemID)
	}
	_, _ = tx.Exec("insert into item_fts(rowid,title,num) values(?,?,?)", itemID, title, num)
	_, _ = tx.Exec("insert into scan_dir(library_id,rel_dir,dir_mtime,last_scan_at) values(?,?,?,?) on conflict(library_id,rel_dir) do update set dir_mtime=excluded.dir_mtime,last_scan_at=excluded.last_scan_at", libID, relDir, dirMtime, now)
	if err := tx.Commit(); err != nil {
		return false, err
	}
	c.invalidateItemsCache()
	c.statusMu.Lock()
	c.scannedItems++
	c.statusMu.Unlock()
	if emit {
		action := "updated"
		if isNew || existingDeleted > 0 {
			action = "added"
		}
		c.s.sseBroadcast("item", map[string]any{
			"action": action, "id": pubID, "lib": lib.Name, "num": num, "name": title,
			"poster": "/api/emby/poster?id=" + pubID + "&v=2", "ts": now,
		})
		if oldFileCount > 0 && len(videos) > oldFileCount && action != "added" {
			c.s.sseBroadcast("item", map[string]any{
				"action": "episode_added", "id": pubID, "lib": lib.Name, "num": num, "name": title, "ts": now,
			})
		}
		if c.watchEnabled && c.watcher != nil {
			if action == "added" {
				c.s.catalogNotifyAdded(itemID, pubID, title, lib.Name, num, ov, "new_item")
			} else if oldFileCount > 0 && len(videos) > oldFileCount {
				c.s.catalogNotifyAdded(itemID, pubID, title, lib.Name, num, ov, "new_episode")
			}
		}
	}
	if isNew {
		log.Printf("[catalog] added %s %s (%s)", pubID, title, lib.Name)
	}
	return isNew, nil
}

func (c *Catalog) reconcileMissing(libID int64, seen map[string]bool) int {
	if c == nil || c.db == nil || libID <= 0 {
		return 0
	}
	rows := c.queryMaps("select id,rel_dir,public_id,title,num from item where library_id=? and deleted_at=0", libID)
	type staleItem struct {
		id              int64
		pub, title, num string
	}
	var stale []staleItem
	for _, r := range rows {
		rel := mapStr(r, "rel_dir")
		if !seen[rel] {
			stale = append(stale, staleItem{id: mapInt64Must(r, "id"), pub: mapStr(r, "public_id"), title: mapStr(r, "title"), num: mapStr(r, "num")})
		}
	}
	if len(stale) == 0 {
		return 0
	}
	now := time.Now().Unix()
	c.writeMu.Lock()
	tx, err := c.db.Begin()
	if err != nil {
		c.writeMu.Unlock()
		return 0
	}
	var userFileIDs []int64
	for _, it := range stale {
		userFileIDs = append(userFileIDs, c.deleteItemMediaFilesTx(tx, it.id)...)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, it.id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", it.id)
	}
	if e := tx.Commit(); e != nil {
		log.Printf("[catalog] reconcile commit library %d: %v", libID, e)
		c.writeMu.Unlock()
		return 0
	}
	c.writeMu.Unlock()
	if c.s != nil && len(userFileIDs) > 0 {
		c.s.deleteUserDataForFiles(userFileIDs)
	}
	c.invalidateItemsCache()
	for _, it := range stale {
		c.s.sseBroadcast("item", map[string]any{"action": "removed", "id": it.pub, "name": it.title, "num": it.num, "ts": now})
		c.s.emit("info", "item", "item.removed", "条目已移除: "+it.title, map[string]any{"public_id": it.pub, "num": it.num})
	}
	log.Printf("[catalog] reconciled %d missing items in library %d", len(stale), libID)
	return len(stale)
}

func (c *Catalog) reconcileMissingPrefix(libID int64, relPrefix string, seen map[string]bool) int {
	if c == nil || c.db == nil || libID <= 0 {
		return 0
	}
	rows := c.queryMaps("select id,rel_dir,public_id,title,num from item where library_id=? and deleted_at=0 and (rel_dir=? or rel_dir like ?)", libID, relPrefix, relPrefix+"/%")
	type staleItem struct {
		id              int64
		pub, title, num string
	}
	var stale []staleItem
	for _, r := range rows {
		rel := mapStr(r, "rel_dir")
		if !seen[rel] {
			stale = append(stale, staleItem{id: mapInt64Must(r, "id"), pub: mapStr(r, "public_id"), title: mapStr(r, "title"), num: mapStr(r, "num")})
		}
	}
	if len(stale) == 0 {
		return 0
	}
	now := time.Now().Unix()
	c.writeMu.Lock()
	tx, err := c.db.Begin()
	if err != nil {
		c.writeMu.Unlock()
		return 0
	}
	var userFileIDs []int64
	for _, it := range stale {
		userFileIDs = append(userFileIDs, c.deleteItemMediaFilesTx(tx, it.id)...)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, it.id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", it.id)
	}
	if e := tx.Commit(); e != nil {
		c.writeMu.Unlock()
		return 0
	}
	c.writeMu.Unlock()
	if c.s != nil && len(userFileIDs) > 0 {
		c.s.deleteUserDataForFiles(userFileIDs)
	}
	c.invalidateItemsCache()
	for _, it := range stale {
		c.s.sseBroadcast("item", map[string]any{"action": "removed", "id": it.pub, "name": it.title, "num": it.num, "ts": now})
		c.s.emit("info", "item", "item.removed", "条目已移除: "+it.title, map[string]any{"public_id": it.pub, "num": it.num})
	}
	return len(stale)
}

func (c *Catalog) softDeleteFolder(lib Library, libID int64, root, folder string) {
	rel, err := filepath.Rel(root, folder)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	rel = filepath.ToSlash(rel)
	if rel == "" || rel == "." {
		return
	}
	rows := c.queryMaps("select id,public_id,title,num from item where library_id=? and deleted_at=0 and (rel_dir=? or rel_dir like ?)", libID, rel, rel+"/%")
	if len(rows) == 0 {
		return
	}
	now := time.Now().Unix()
	c.writeMu.Lock()
	tx, err := c.db.Begin()
	if err != nil {
		c.writeMu.Unlock()
		return
	}
	for _, r := range rows {
		id := mapInt64Must(r, "id")
		c.deleteItemMediaFilesTx(tx, id)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", id)
	}
	if e := tx.Commit(); e != nil {
		c.writeMu.Unlock()
		return
	}
	c.writeMu.Unlock()
	c.invalidateItemsCache()
	for _, r := range rows {
		c.s.sseBroadcast("item", map[string]any{
			"action": "removed", "id": mapStr(r, "public_id"), "lib": lib.Name,
			"num": mapStr(r, "num"), "name": mapStr(r, "title"), "ts": now,
		})
		c.s.emit("info", "item", "item.removed", "条目已移除: "+mapStr(r, "title"), map[string]any{"public_id": mapStr(r, "public_id"), "lib": lib.Name, "num": mapStr(r, "num")})
	}
}

// deleteItemMediaFilesTx removes media_file rows for an item and returns the
// removed file ids so the caller can purge user data from the state db after
// the catalog transaction commits.
func (c *Catalog) deleteItemMediaFilesTx(tx *sql.Tx, itemID int64) []int64 {
	var ids []int64
	if rows, err := tx.Query("select id from media_file where item_id=?", itemID); err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			_, _ = tx.Exec("delete from subtitle where media_file_id=?", id)
		}
	}
	_, _ = tx.Exec("delete from media_file where item_id=?", itemID)
	return ids
}

func dirHasVideo(dir string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !e.IsDir() && hasVideoExt(e.Name()) {
			return true
		}
	}
	return false
}

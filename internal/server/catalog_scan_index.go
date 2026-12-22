package server

import (
	"database/sql"
	"log"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
		if nfopkg.HasVideoExt(e.Name()) {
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
		if parent != folder && store.DirExists(parent) && strings.HasPrefix(filepath.Clean(parent), filepath.Clean(root)) {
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
	nfo := nfopkg.NfoFull(metaDir)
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
	ov = store.CleanPlot(ov)
	posterPath := nfopkg.FindPoster(metaDir, metaNames)
	backdropPath := nfopkg.FindArt(metaDir, []string{"fanart", "backdrop", "thumb"})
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

	c.wq.Lock()
	defer c.wq.Unlock()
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
				v, hostPath, kind, sz, mt, container, nfopkg.VerLabel(v, 0, 0), epSeason, epNo, isPrimary, hasSub, strmURL, mid); e != nil {
				log.Printf("[catalog] update media_file %s: %v", hostPath, e)
				continue
			}
			_, _ = tx.Exec("delete from media_probe where media_file_id=? and probed_mtime<>?", mid, mt)
			_, _ = tx.Exec("delete from subtitle where media_file_id=?", mid)
		} else {
			if e := tx.QueryRow(`insert into media_file(item_id,rel_path,host_path,kind,size,mtime,container,version_label,season_no,episode_no,is_primary,has_sub,strm_url)
				values(?,?,?,?,?,?,?,?,?,?,?,?,?) returning id`, itemID, v, hostPath, kind, sz, mt, container, nfopkg.VerLabel(v, 0, 0), epSeason, epNo, isPrimary, hasSub, strmURL).Scan(&mid); e != nil {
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

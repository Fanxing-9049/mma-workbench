package main

import (
	"database/sql"
	"encoding/json"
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

type catalogVideoGroup struct {
	key          string
	videos       []string
	primary      string
	nfo          map[string]any
	nfoPath      string
	posterPath   string
	backdropPath string
	title        string
	num          string
}

var catalogNumRe = regexp.MustCompile(`^([A-Za-z0-9]+)-(\d+)`)

func itemFolderRel(rel string) string {
	if i := strings.Index(rel, "#"); i >= 0 {
		return rel[:i]
	}
	return rel
}

func catalogCanonicalNum(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	m := catalogNumRe.FindStringSubmatch(s)
	if len(m) < 3 {
		return ""
	}
	prefix := m[1]
	// 005AOZ-325 这类以 0 开头的数字前缀视为版本前缀，归一化为 AOZ-325；
	// 200GANA / 118JNT / 390JAC 等正常系列前缀保持不变。
	if strings.HasPrefix(prefix, "0") {
		i := 0
		for i < len(prefix) && prefix[i] >= '0' && prefix[i] <= '9' {
			i++
		}
		if i > 0 && i < len(prefix) {
			prefix = prefix[i:]
		}
	}
	suffix := strings.TrimLeft(m[2], "0")
	if suffix == "" {
		suffix = "0"
	}
	return prefix + "-" + suffix
}

func catalogSanitizeKey(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "unknown"
	}
	r := strings.NewReplacer("#", "_", "/", "_", "\\", "_", " ", "_")
	return r.Replace(s)
}

func catalogVideoStem(v string) string {
	return strings.TrimSuffix(v, filepath.Ext(v))
}

// catalogDeleteMediaFileTx 删除单个 media_file 及其关联状态，避免留下孤儿行。
func catalogDeleteMediaFileTx(tx *sql.Tx, mid int64) {
	if tx == nil || mid <= 0 {
		return
	}
	_, _ = tx.Exec("delete from subtitle where media_file_id=?", mid)
	_, _ = tx.Exec("delete from media_user where media_file_id=?", mid)
	_, _ = tx.Exec("delete from play_progress where media_file_id=?", mid)
	_, _ = tx.Exec("delete from play_history where media_file_id=?", mid)
	_, _ = tx.Exec("delete from media_file where id=?", mid)
}

func catalogDeleteItemMediaFilesTx(tx *sql.Tx, itemID int64) {
	if tx == nil || itemID <= 0 {
		return
	}
	rows, err := tx.Query("select id from media_file where item_id=?", itemID)
	if err != nil {
		return
	}
	ids := []int64{}
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		catalogDeleteMediaFileTx(tx, id)
	}
}

func catalogNfoForStem(folder string, names []string, stem string) (map[string]any, string) {
	lower := map[string]string{}
	for _, n := range names {
		lower[strings.ToLower(n)] = n
	}
	for _, cand := range []string{stem + ".nfo", stem + "-mediainfo.nfo"} {
		if f, ok := lower[strings.ToLower(cand)]; ok {
			p := filepath.Join(folder, f)
			if m, ok2 := parseNfoFile(p); ok2 {
				return m, p
			}
		}
	}
	return map[string]any{}, ""
}

func isCatalogImage(lf string) bool {
	return strings.HasSuffix(lf, ".jpg") || strings.HasSuffix(lf, ".jpeg") || strings.HasSuffix(lf, ".png") || strings.HasSuffix(lf, ".webp")
}

func catalogFindGroupImage(folder string, names []string, g *catalogVideoGroup, keys []string, poster bool) string {
	stems := []string{}
	for _, v := range g.videos {
		stems = append(stems, strings.ToLower(catalogVideoStem(v)))
	}
	// 优先精确的 <stem>-poster / <stem>-fanart 等
	for _, s := range stems {
		for _, k := range keys {
			for _, n := range names {
				lf := strings.ToLower(n)
				if !isCatalogImage(lf) || !strings.Contains(lf, k) {
					continue
				}
				if strings.HasPrefix(lf, s+"-"+k) || strings.HasPrefix(lf, s+"_"+k) {
					return filepath.Join(folder, n)
				}
			}
		}
	}
	// 再按视频 stem / 组 key 前缀匹配
	keyLower := strings.ToLower(g.key)
	for _, n := range names {
		lf := strings.ToLower(n)
		if !isCatalogImage(lf) {
			continue
		}
		if poster && !strings.Contains(lf, "poster") {
			continue
		}
		for _, k := range keys {
			if !strings.Contains(lf, k) {
				continue
			}
			for _, s := range stems {
				if strings.HasPrefix(lf, s) {
					return filepath.Join(folder, n)
				}
			}
			if keyLower != "" && strings.Contains(lf, keyLower) {
				return filepath.Join(folder, n)
			}
		}
	}
	return ""
}

func catalogSeriesFolder(base, metaDir string, videos []string) bool {
	if len(videos) == 0 {
		return false
	}
	if isSeasonFolderName(base) {
		return true
	}
	if !fileExists(filepath.Join(metaDir, "tvshow.nfo")) {
		return false
	}
	for _, v := range videos {
		if _, _, ok := catalogEpisodeInfo(v); !ok {
			return false
		}
	}
	return true
}

func catalogBuildGroups(folder string, names, videos []string, base, metaDir string, metaNames []string) []catalogVideoGroup {
	if catalogSeriesFolder(base, metaDir, videos) {
		nfo := map[string]any{}
		nfoPath := ""
		if metaDir != "" {
			if m, ok := parseNfoFile(filepath.Join(metaDir, "tvshow.nfo")); ok {
				nfo = m
				nfoPath = filepath.Join(metaDir, "tvshow.nfo")
			} else if m := nfoFull(metaDir); len(m) > 0 {
				nfo = m
				if f := str(m["file"]); f != "" {
					nfoPath = filepath.Join(metaDir, f)
				}
			}
		}
		g := catalogVideoGroup{key: "series", videos: append([]string(nil), videos...), nfo: nfo, nfoPath: nfoPath}
		g.primary = videos[0]
		g.title = str(nfo["title"])
		if g.title == "" && metaDir != folder {
			g.title = stripYearSuffix(filepath.Base(metaDir))
		}
		if g.title == "" {
			g.title = base
		}
		g.num = str(nfo["num"])
		if g.num == "" {
			g.num = numOf(base)
			if g.num == "" && metaDir != folder {
				g.num = numOf(filepath.Base(metaDir))
			}
		}
		g.posterPath = findPoster(metaDir, metaNames)
		g.backdropPath = findArt(metaDir, []string{"fanart", "backdrop", "thumb"})
		return []catalogVideoGroup{g}
	}
	byKey := map[string]*catalogVideoGroup{}
	order := []string{}
	for _, v := range videos {
		stem := catalogVideoStem(v)
		nfo, nfoPath := catalogNfoForStem(folder, names, stem)
		numRaw := str(nfo["num"])
		if numRaw == "" {
			numRaw = numOf(stem)
		}
		key := catalogCanonicalNum(numRaw)
		if key == "" {
			key = "stem:" + strings.ToUpper(stem)
		}
		key = catalogSanitizeKey(key)
		g := byKey[key]
		if g == nil {
			g = &catalogVideoGroup{key: key, nfo: nfo, nfoPath: nfoPath}
			byKey[key] = g
			order = append(order, key)
		}
		g.videos = append(g.videos, v)
		if len(g.nfo) == 0 && len(nfo) > 0 {
			g.nfo = nfo
			g.nfoPath = nfoPath
		}
	}
	sort.Strings(order)
	groups := make([]catalogVideoGroup, 0, len(order))
	for _, key := range order {
		g := byKey[key]
		// 选主文件：与文件夹同名优先，其次非 LTX，最后第一个
		g.primary = g.videos[0]
		for _, v := range g.videos {
			if strings.EqualFold(catalogVideoStem(v), base) {
				g.primary = v
				break
			}
		}
		if strings.Contains(strings.ToUpper(g.primary), "LTX") {
			for _, v := range g.videos {
				if !strings.Contains(strings.ToUpper(v), "LTX") {
					g.primary = v
					break
				}
			}
		}
		pstem := catalogVideoStem(g.primary)
		if nfo, np := catalogNfoForStem(folder, names, pstem); len(nfo) > 0 {
			g.nfo = nfo
			g.nfoPath = np
		}
		if len(order) == 1 && len(g.nfo) == 0 && metaDir != "" {
			// 单组且没有同名 NFO 时沿用原来的文件夹级 NFO
			if m := nfoFull(metaDir); len(m) > 0 {
				g.nfo = m
			}
		}
		g.title = str(g.nfo["title"])
		g.num = str(g.nfo["num"])
		if g.num == "" {
			g.num = numOf(pstem)
		}
		if g.title == "" {
			if len(order) > 1 {
				g.title = strings.TrimSpace(pstem)
			} else if metaDir != folder {
				g.title = stripYearSuffix(filepath.Base(metaDir))
			} else {
				g.title = base
			}
		}
		if g.num == "" && len(order) == 1 {
			g.num = numOf(base)
			if g.num == "" && metaDir != folder {
				g.num = numOf(filepath.Base(metaDir))
			}
		}
		groups = append(groups, *g)
	}
	multi := len(groups) > 1
	for i := range groups {
		g := &groups[i]
		if multi {
			g.posterPath = catalogFindGroupImage(folder, names, g, []string{"poster"}, true)
			g.backdropPath = catalogFindGroupImage(folder, names, g, []string{"fanart", "backdrop", "thumb"}, false)
			if g.posterPath == "" {
				g.posterPath = findPoster(folder, names)
			}
			if g.backdropPath == "" {
				g.backdropPath = findArt(folder, []string{"fanart", "backdrop", "thumb"})
			}
		} else {
			g.posterPath = findPoster(metaDir, metaNames)
			g.backdropPath = findArt(metaDir, []string{"fanart", "backdrop", "thumb"})
		}
	}
	return groups
}

func catalogShowRootVideos(folder string) ([]string, int64, bool) {
	if !fileExists(filepath.Join(folder, "tvshow.nfo")) {
		return nil, 0, false
	}
	videos := []string{}
	hasSeason := false
	var mtime int64
	baseDepth := strings.Count(filepath.Clean(folder), string(os.PathSeparator))
	_ = filepath.Walk(folder, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if p != folder {
			if info.IsDir() {
				name := filepath.Base(p)
				if strings.HasPrefix(name, ".") || isCatalogExtraDir(name) {
					return filepath.SkipDir
				}
				depth := strings.Count(filepath.Clean(p), string(os.PathSeparator)) - baseDepth
				if depth > 2 {
					return filepath.SkipDir
				}
				if isSeasonFolderName(name) {
					hasSeason = true
				}
			} else if isVideo(info.Name()) {
				if rel, e := filepath.Rel(folder, p); e == nil {
					videos = append(videos, filepath.ToSlash(rel))
				}
			}
		}
		if mt := info.ModTime().Unix(); mt > mtime {
			mtime = mt
		}
		return nil
	})
	if len(videos) == 0 || (!hasSeason && len(videos) < 2) {
		return nil, 0, false
	}
	sort.Strings(videos)
	return videos, mtime, true
}

func catalogIndexShowFolderTx(tx *sql.Tx, libID int64, lib Library, folder, relDir string, videos []string, dirMtime int64, force, emit, bulk bool) (bool, error) {
	if !force && catalogScanDirUnchanged(tx, libID, relDir, dirMtime) {
		return false, nil
	}
	ents, err := os.ReadDir(folder)
	if err != nil {
		return false, nil
	}
	names := []string{}
	for _, e := range ents {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	nfo := map[string]any{}
	nfoPath := ""
	if m, ok := parseNfoFile(filepath.Join(folder, "tvshow.nfo")); ok {
		nfo = m
		nfoPath = filepath.Join(folder, "tvshow.nfo")
	}
	base := filepath.Base(folder)
	title := str(nfo["title"])
	if title == "" {
		title = stripYearSuffix(base)
	}
	if title == "" {
		title = base
	}
	num := str(nfo["num"])
	if num == "" {
		num = numOf(base)
	}
	g := catalogVideoGroup{
		key: relDir, videos: videos, primary: videos[0], nfo: nfo, nfoPath: nfoPath,
		title: title, num: num,
		posterPath: findPoster(folder, names), backdropPath: findArt(folder, []string{"fanart", "backdrop", "thumb"}),
	}
	now := time.Now().Unix()
	rows, e := tx.Query("select id,rel_dir,deleted_at from item where library_id=? and (rel_dir=? or rel_dir like ? or rel_dir like ?)", libID, relDir, relDir+"/%", relDir+"#%")
	if e == nil {
		type oldRow struct {
			id      int64
			rel     string
			deleted int64
		}
		old := []oldRow{}
		for rows.Next() {
			var r oldRow
			if rows.Scan(&r.id, &r.rel, &r.deleted) == nil {
				old = append(old, r)
			}
		}
		rows.Close()
		for _, r := range old {
			if r.rel == relDir {
				continue
			}
			catalogDeleteItemMediaFilesTx(tx, r.id)
			if r.deleted == 0 {
				_, _ = tx.Exec("update item set deleted_at=? where id=?", now, r.id)
				_, _ = tx.Exec("delete from item_fts where rowid=?", r.id)
			}
		}
	}
	isNew, err := catalogIndexGroupTx(tx, libID, lib, folder, relDir, g, force, emit, bulk, dirMtime, now)
	if err != nil {
		return false, err
	}
	_, _ = tx.Exec("insert into scan_dir(library_id,rel_dir,dir_mtime,last_scan_at) values(?,?,?,?) on conflict(library_id,rel_dir) do update set dir_mtime=excluded.dir_mtime,last_scan_at=excluded.last_scan_at", libID, relDir, dirMtime, now)
	return isNew, nil
}

func catalogIndexFolderTx(tx *sql.Tx, libID int64, lib Library, folder string, force, emit bool, bulk bool) (bool, error) {
	root := libraryHostRoot(lib)
	relDir, err := filepath.Rel(root, folder)
	if err != nil || relDir == "." {
		relDir = "."
	}
	if strings.HasPrefix(relDir, "..") {
		return false, nil
	}
	if videos, mtime, ok := catalogShowRootVideos(folder); ok {
		return catalogIndexShowFolderTx(tx, libID, lib, folder, relDir, videos, mtime, force, emit, bulk)
	}
	ents, err := os.ReadDir(folder)
	if err != nil {
		return false, nil
	}
	names := []string{}
	videos := []string{}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
		if isVideo(e.Name()) {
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
		if parent != folder && dirExists(parent) {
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
	var dirMtime int64
	if st, err := os.Stat(folder); err == nil {
		dirMtime = st.ModTime().Unix()
	}
	if !force {
		var m int64
		if e := tx.QueryRow("select dir_mtime from scan_dir where library_id=? and rel_dir=?", libID, relDir).Scan(&m); e == nil && m == dirMtime {
			var n int
			if e := tx.QueryRow("select count(*) from item where library_id=? and deleted_at=0 and (rel_dir=? or instr(rel_dir,?)=1)", libID, relDir, relDir+"#").Scan(&n); e == nil && n > 0 {
				return false, nil
			}
		}
	}
	groups := catalogBuildGroups(folder, names, videos, base, metaDir, metaNames)
	if len(groups) == 0 {
		return false, nil
	}
	multi := len(groups) > 1
	for i := range groups {
		if multi {
			groups[i].key = relDir + "#" + groups[i].key
		} else {
			groups[i].key = relDir
		}
	}
	now := time.Now().Unix()
	// 处理旧数据：多组时把原来的 folder 级 item 复用为第一组；单组时把旧的 # 后缀 item 复用回 folder 级
	type exRow struct {
		id      int64
		rel     string
		deleted int64
	}
	existing := []exRow{}
	if rows, e := tx.Query("select id,rel_dir,deleted_at from item where library_id=? and (rel_dir=? or instr(rel_dir,?)=1)", libID, relDir, relDir+"#"); e == nil {
		for rows.Next() {
			var r exRow
			if rows.Scan(&r.id, &r.rel, &r.deleted) == nil {
				existing = append(existing, r)
			}
		}
		rows.Close()
	}
	hasRel := func(rel string) bool {
		for _, r := range existing {
			if r.rel == rel && r.deleted == 0 {
				return true
			}
		}
		return false
	}
	if multi {
		if !hasRel(groups[0].key) {
			for _, r := range existing {
				if r.rel == relDir && r.deleted == 0 {
					_, _ = tx.Exec("update item set rel_dir=? where id=?", groups[0].key, r.id)
					break
				}
			}
		}
	} else if !hasRel(relDir) {
		for _, r := range existing {
			if r.rel != relDir && r.deleted == 0 {
				_, _ = tx.Exec("update item set rel_dir=? where id=?", relDir, r.id)
				break
			}
		}
	}
	keep := map[string]bool{}
	for _, g := range groups {
		keep[g.key] = true
	}
	// 先清理不属于当前 groups 的旧 item（包括之前已软删但仍占用 host_path 的旧拆分条目），
	// 否则 media_file 的 host_path 唯一索引会让新分集写入静默失败。
	if rows, e := tx.Query("select id,rel_dir,deleted_at from item where library_id=? and (rel_dir=? or instr(rel_dir,?)=1)", libID, relDir, relDir+"#"); e == nil {
		old := []exRow{}
		for rows.Next() {
			var r exRow
			if rows.Scan(&r.id, &r.rel, &r.deleted) == nil {
				old = append(old, r)
			}
		}
		rows.Close()
		for _, r := range old {
			if keep[r.rel] && r.deleted == 0 {
				continue
			}
			catalogDeleteItemMediaFilesTx(tx, r.id)
			if r.deleted == 0 {
				_, _ = tx.Exec("update item set deleted_at=? where id=?", now, r.id)
				_, _ = tx.Exec("delete from item_fts where rowid=?", r.id)
			}
		}
	}
	anyNew := false
	for _, g := range groups {
		isNew, err := catalogIndexGroupTx(tx, libID, lib, folder, relDir, g, force, emit, bulk, dirMtime, now)
		if err != nil {
			return false, err
		}
		if isNew {
			anyNew = true
		}
	}
	_, _ = tx.Exec("insert into scan_dir(library_id,rel_dir,dir_mtime,last_scan_at) values(?,?,?,?) on conflict(library_id,rel_dir) do update set dir_mtime=excluded.dir_mtime,last_scan_at=excluded.last_scan_at", libID, relDir, dirMtime, now)
	return anyNew, nil
}

func catalogIndexGroupTx(tx *sql.Tx, libID int64, lib Library, folder, folderRel string, g catalogVideoGroup, force, emit, bulk bool, dirMtime, now int64) (bool, error) {
	var existingID int64
	var existingPub string
	var existingCreated int64
	var existingDeleted int64
	err := tx.QueryRow("select id,public_id,date_created,deleted_at from item where library_id=? and rel_dir=?", libID, g.key).Scan(&existingID, &existingPub, &existingCreated, &existingDeleted)
	isNew := err == sql.ErrNoRows
	nfo := g.nfo
	title := g.title
	ov := strings.TrimSpace(catFirst(str(nfo["plot"]), str(nfo["outline"])))
	ov = cleanPlot(ov)
	num := g.num
	newestDate := int64(0)
	for _, v := range g.videos {
		if st, e := os.Stat(filepath.Join(folder, v)); e == nil {
			if mt := st.ModTime().Unix(); mt > newestDate {
				newestDate = mt
			}
		}
	}
	if newestDate == 0 {
		newestDate = now
	}
	date := newestDate
	if !isNew && existingCreated > 0 {
		date = existingCreated
	}
	posterPath := g.posterPath
	backdropPath := g.backdropPath
	hasPoster := 0
	if posterPath != "" {
		hasPoster = 1
	}
	hasOv := 0
	if ov != "" {
		hasOv = 1
	}
	tags, _ := json.Marshal(nfoArr(nfo, "tags"))
	genres, _ := json.Marshal(nfoArr(nfo, "genres"))
	actors, _ := json.Marshal(nfoArr(nfo, "actors"))
	year := int64(0)
	if y := str(nfo["year"]); isDigits(y) {
		year, _ = strconv.ParseInt(y, 10, 64)
	}
	var nfoMtime int64
	if g.nfoPath != "" {
		if st, e := os.Stat(g.nfoPath); e == nil {
			nfoMtime = st.ModTime().Unix()
		}
	}
	pubID := existingPub
	if isNew || pubID == "" {
		pubID = catalogHashID(lib.Name, g.key)
	}
	var itemID int64
	var oldFileCount int
	if isNew {
		err = tx.QueryRow(`insert into item(public_id,library_id,rel_dir,title,sort_title,num,year,premiere_date,studio,runtime,overview,tags,genres,actors,original,series,label,publisher,date_created,updated_at,nfo_mtime,has_poster,has_overview,deleted_at)
			values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0) returning id`,
			pubID, libID, g.key, title, title, num, year, str(nfo["premiered"]), str(nfo["studio"]), str(nfo["runtime"]), ov,
			string(tags), string(genres), string(actors), str(nfo["original"]), str(nfo["series"]), str(nfo["label"]), str(nfo["publisher"]),
			date, now, nfoMtime, hasPoster, hasOv).Scan(&itemID)
	} else {
		itemID = existingID
		_, err = tx.Exec(`update item set title=?,sort_title=?,num=?,year=?,premiere_date=?,studio=?,runtime=?,overview=?,tags=?,genres=?,actors=?,original=?,series=?,label=?,publisher=?,updated_at=?,nfo_mtime=?,has_poster=?,has_overview=?,poster_ver=poster_ver+1,deleted_at=0 where id=?`,
			title, title, num, year, str(nfo["premiered"]), str(nfo["studio"]), str(nfo["runtime"]), ov,
			string(tags), string(genres), string(actors), str(nfo["original"]), str(nfo["series"]), str(nfo["label"]), str(nfo["publisher"]),
			now, nfoMtime, hasPoster, hasOv, itemID)
	}
	if err != nil {
		return false, err
	}
	if !isNew {
		oldByRel := map[string]int64{}
		oldByID := map[int64]string{}
		if rows, e := tx.Query("select id,rel_path from media_file where item_id=?", itemID); e == nil {
			for rows.Next() {
				var id int64
				var rel string
				if rows.Scan(&id, &rel) == nil {
					key := filepath.ToSlash(rel)
					oldByRel[key] = id
					oldByID[id] = rel
				}
			}
			rows.Close()
		}
		oldFileCount = len(oldByID)
		// 老剧新增分集或软删条目重新入库时刷新入库时间，首页“最新入库/轮播”才能看到更新。
		if existingDeleted > 0 || len(g.videos) > oldFileCount {
			if _, e := tx.Exec("update item set date_created=? where id=?", now, itemID); e != nil {
				log.Printf("[catalog] update date_created %d: %v", itemID, e)
			}
		}
		usedIDs := map[int64]bool{}
		for _, v := range g.videos {
			relKey := filepath.ToSlash(v)
			vh := filepath.Join(folder, v)
			st, _ := os.Stat(vh)
			var sz, mt int64
			if st != nil {
				sz = st.Size()
				mt = st.ModTime().Unix()
			}
			kind := "local"
			if strings.HasSuffix(strings.ToLower(v), ".strm") {
				kind = "strm"
			}
			isPrimary := 0
			if v == g.primary {
				isPrimary = 1
			}
			subs := listSubFiles(vh)
			hasSub := 0
			if len(subs) > 0 {
				hasSub = 1
			}
			container := strings.TrimPrefix(filepath.Ext(v), ".")
			mid := oldByRel[relKey]
			if mid <= 0 {
				var existingFileID, existingItemID, existingDeleted int64
				if e := tx.QueryRow(`select mf.id, mf.item_id, coalesce(i.deleted_at,0) from media_file mf left join item i on i.id=mf.item_id where mf.host_path=? limit 1`, vh).Scan(&existingFileID, &existingItemID, &existingDeleted); e == nil {
					if existingItemID == itemID {
						mid = existingFileID
					} else if existingDeleted > 0 {
						catalogDeleteMediaFileTx(tx, existingFileID)
					} else {
						log.Printf("[catalog] media_file host_path conflict %s (file %d item %d vs item %d)", vh, existingFileID, existingItemID, itemID)
						continue
					}
				}
			}
			if mid > 0 {
				if _, e := tx.Exec(`update media_file set rel_path=?,host_path=?,kind=?,size=?,mtime=?,container=?,version_label=?,is_primary=?,has_sub=? where id=?`,
					v, vh, kind, sz, mt, container, verLabel(v, 0, 0), isPrimary, hasSub, mid); e != nil {
					log.Printf("[catalog] update media_file %s: %v", vh, e)
					continue
				}
				_, _ = tx.Exec("delete from subtitle where media_file_id=?", mid)
			} else {
				if e := tx.QueryRow(`insert into media_file(item_id,rel_path,host_path,kind,size,mtime,container,version_label,is_primary,has_sub)
					values(?,?,?,?,?,?,?,?,?,?) returning id`, itemID, v, vh, kind, sz, mt, container, verLabel(v, 0, 0), isPrimary, hasSub).Scan(&mid); e != nil {
					log.Printf("[catalog] insert media_file %s: %v", vh, e)
					continue
				}
			}
			usedIDs[mid] = true
			for _, sf := range subs {
				_, _ = tx.Exec(`insert into subtitle(media_file_id,rel_path,lang,label,format,mtime) values(?,?,?,?,?,?)
					on conflict(media_file_id,rel_path) do update set lang=excluded.lang,label=excluded.label,format=excluded.format,mtime=excluded.mtime`,
					mid, sf.Name, sf.Lang, sf.Label, strings.TrimPrefix(strings.ToLower(filepath.Ext(sf.Name)), "."), mt)
			}
		}
		for id := range oldByID {
			if !usedIDs[id] {
				catalogDeleteMediaFileTx(tx, id)
			}
		}
	} else {
		for _, v := range g.videos {
			vh := filepath.Join(folder, v)
			st, _ := os.Stat(vh)
			var sz, mt int64
			if st != nil {
				sz = st.Size()
				mt = st.ModTime().Unix()
			}
			kind := "local"
			if strings.HasSuffix(strings.ToLower(v), ".strm") {
				kind = "strm"
			}
			isPrimary := 0
			if v == g.primary {
				isPrimary = 1
			}
			subs := listSubFiles(vh)
			hasSub := 0
			if len(subs) > 0 {
				hasSub = 1
			}
			var mid int64
			if e := tx.QueryRow(`insert into media_file(item_id,rel_path,host_path,kind,size,mtime,container,version_label,is_primary,has_sub)
				values(?,?,?,?,?,?,?,?,?,?) returning id`, itemID, v, vh, kind, sz, mt, strings.TrimPrefix(filepath.Ext(v), "."), verLabel(v, 0, 0), isPrimary, hasSub).Scan(&mid); e == nil {
				for _, sf := range subs {
					_, _ = tx.Exec(`insert into subtitle(media_file_id,rel_path,lang,label,format,mtime) values(?,?,?,?,?,?)
						on conflict(media_file_id,rel_path) do update set lang=excluded.lang,label=excluded.label,format=excluded.format,mtime=excluded.mtime`,
						mid, sf.Name, sf.Lang, sf.Label, strings.TrimPrefix(strings.ToLower(filepath.Ext(sf.Name)), "."), mt)
				}
			} else {
				log.Printf("[catalog] insert media_file %s: %v", vh, e)
			}
		}
	}
	if !isNew {
		_, _ = tx.Exec("delete from artwork where item_id=?", itemID)
	}
	if posterPath != "" {
		rel := filepath.Base(posterPath)
		if r, e := filepath.Rel(folder, posterPath); e == nil {
			rel = r
		}
		_, _ = tx.Exec("insert or ignore into artwork(item_id,kind,rel_path,mtime) values(?,?,?,?)", itemID, "poster", rel, now)
	}
	if backdropPath != "" {
		rel := filepath.Base(backdropPath)
		if r, e := filepath.Rel(folder, backdropPath); e == nil {
			rel = r
		}
		_, _ = tx.Exec("insert or ignore into artwork(item_id,kind,rel_path,mtime) values(?,?,?,?)", itemID, "backdrop", rel, now)
	}
	if !isNew {
		_, _ = tx.Exec("delete from item_fts where rowid=?", itemID)
	}
	if !bulk {
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) values(?,?,?)", itemID, title, num)
	}
	if isNew && emit {
		posterURL := fmt.Sprintf("/api/emby/poster?id=%s&v=2", pubID)
		payload := map[string]any{"action": "added", "id": pubID, "lib": lib.Name, "num": num, "name": title, "poster": posterURL, "ts": now}
		sseBroadcast("item", payload)
		go notifyItemEvent(itemID, pubID, "new_item", title, lib.Name, num, posterPath, ov)
	} else if !isNew && emit && oldFileCount > 0 && len(g.videos) > oldFileCount {
		posterURL := fmt.Sprintf("/api/emby/poster?id=%s&v=2", pubID)
		payload := map[string]any{"action": "updated", "id": pubID, "lib": lib.Name, "num": num, "name": title, "poster": posterURL, "ts": now}
		sseBroadcast("item", payload)
		go notifyItemEvent(itemID, pubID, "new_episode", title, lib.Name, num, posterPath, ov)
	}
	if isNew {
		log.Printf("[catalog] added %s %s (%s)", pubID, title, lib.Name)
	}
	return isNew, nil
}

// catalogMigrateSplitFolders 一次性迁移：把旧索引中“同一目录多番号被塞进一个 item”的目录重新拆分。
func catalogMigrateSplitFolders() int {
	if catalogDB == nil {
		return 0
	}
	type cand struct {
		libID   int64
		rel     string
		libName string
		source  string
		root    string
		host    string
		keys    map[string]bool
	}
	cands := []cand{}
	index := map[string]int{}
	rows, err := catalogDB.Query(`select i.library_id, i.rel_dir, l.name, l.source, l.root_path, l.host_root, mf.rel_path
		from item i join library l on l.id=i.library_id
		join media_file mf on mf.item_id=i.id
		where i.deleted_at=0 and instr(i.rel_dir,'#')=0
		  and (select count(*) from media_file mf2 where mf2.item_id=i.id) > 1`)
	if err == nil {
		for rows.Next() {
			var libID int64
			var rel, name, source, root, host, file string
			if rows.Scan(&libID, &rel, &name, &source, &root, &host, &file) != nil {
				continue
			}
			stem := catalogVideoStem(file)
			key := catalogCanonicalNum(numOf(stem))
			if key == "" {
				key = "stem:" + strings.ToUpper(stem)
			}
			idx, ok := index[rel]
			if !ok {
				idx = len(cands)
				index[rel] = idx
				cands = append(cands, cand{libID: libID, rel: rel, libName: name, source: source, root: root, host: host, keys: map[string]bool{}})
			}
			cands[idx].keys[key] = true
		}
		rows.Close()
	}
	reindexed := 0
	pending := 0
	var tx *sql.Tx
	catalogWriteMu.Lock()
	for _, c := range cands {
		if len(c.keys) <= 1 {
			continue
		}
		hostRoot := c.host
		if hostRoot == "" {
			hostRoot = c.root
		}
		folder := filepath.Join(hostRoot, c.rel)
		lib := catalogLibByHostFolder(folder)
		if lib == nil {
			l := Library{Name: c.libName, Source: c.source, Path: c.root}
			lib = &l
		}
		if tx == nil {
			t, err := catalogDB.Begin()
			if err != nil {
				log.Printf("[catalog] split migration begin %s: %v", c.rel, err)
				continue
			}
			tx = t
		}
		_, err := catalogIndexFolderTx(tx, c.libID, *lib, folder, true, false, false)
		if err != nil {
			_ = tx.Rollback()
			tx = nil
			pending = 0
			log.Printf("[catalog] split migration %s: %v", c.rel, err)
			continue
		}
		reindexed++
		pending++
		if pending >= 100 {
			_ = tx.Commit()
			tx = nil
			pending = 0
			catalogItemsCacheClear()
			catalogWriteMu.Unlock()
			catalogWriteMu.Lock()
		}
	}
	if tx != nil {
		_ = tx.Commit()
		tx = nil
	}
	catalogWriteMu.Unlock()
	catalogItemsCacheClear()
	return reindexed
}

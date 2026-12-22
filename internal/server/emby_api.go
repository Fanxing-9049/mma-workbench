package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

func (s *Server) embyLibCounts(lib Library) (map[string]any, error) {
	pat := strings.TrimRight(lib.Path, "/") + "/%"
	db, err := s.embyDB()
	if err != nil {
		return nil, err
	}
	var total, noPoster, noOverview sql.NullInt64
	err = db.QueryRow("select count(*), "+
		"sum(case when Images is null or Images='' or Images not like '%Primary%' then 1 else 0 end), "+
		"sum(case when Overview is null or Overview='' then 1 else 0 end) "+
		"from MediaItems where type=5 and Path like ?", pat).Scan(&total, &noPoster, &noOverview)
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": lib.Name, "total": total.Int64, "no_poster": noPoster.Int64, "no_overview": noOverview.Int64}, nil
}

func (s *Server) embyOverview(force bool) map[string]any {
	if c := s.ensureCatalog(); c.usableNow() {
		return c.overview()
	}
	if v, ok := s.embyOV.Get(force); ok {
		return v
	}
	elibs := []Library{}
	if s.embyDBOk() {
		elibs = s.embyPageLibraries()
	}
	libs := []map[string]any{}
	var total, np, no int64
	if len(elibs) > 0 {
		res := make([]map[string]any, len(elibs))
		errs := make([]error, len(elibs))
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for i, l := range elibs {
			wg.Add(1)
			go func(i int, l Library) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				res[i], errs[i] = s.embyLibCounts(l)
			}(i, l)
		}
		wg.Wait()
		failed := false
		for _, e := range errs {
			if e != nil {
				failed = true
				break
			}
		}
		if failed {
			res = nil
			for _, l := range elibs {
				if x, err := s.embyLibCounts(l); err == nil {
					res = append(res, x)
				}
			}
		}
		for _, x := range res {
			if x == nil {
				continue
			}
			if numInt64(x["total"]) <= 0 {
				continue
			}
			libs = append(libs, x)
			total += numInt64(x["total"])
			np += numInt64(x["no_poster"])
			no += numInt64(x["no_overview"])
		}
	}
	out := map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libs, "ts": unixFloat(time.Now())}
	s.embyOV.Set(out)
	return out
}

// embyItems mirrors _emby_items(q): paged listing of Emby library items with 120s cache.

func (s *Server) embyItems(q url.Values, allowed map[string]bool) (int, any) {
	lib := strings.TrimSpace(q.Get("lib"))
	f := q.Get("filter")
	if f == "" {
		f = "any"
	}
	if _, ok := embyFilters[f]; !ok {
		f = "any"
	}
	term := strings.TrimSpace(q.Get("q"))
	page := store.ParseClampedInt(q.Get("page"), 1, 1, 100000)
	size := store.ParseClampedInt(q.Get("size"), 24, 1, 60)
	if c := s.ensureCatalog(); c.usableNow() {
		return 200, c.items(lib, f, term, page, size, allowed)
	}
	ck := fmt.Sprintf("%s\x00%s\x00%s\x00%d\x00%d", lib, f, term, page, size)
	if payload, ok := s.itemsC.Get(ck); ok {
		return 200, rawJSON(payload)
	}
	if !s.embyDBOk() {
		return 200, map[string]any{"total": 0, "page": page, "size": size, "items": []any{}, "sid": "",
			"error": "未配置 Emby 数据库（library.db）"}
	}
	elibs := s.embyPageLibraries()
	lw, lwa := s.embyLibsWhere(elibs)
	where := []string{"type=5", lw, embyFilters[f]}
	args := append([]any{}, lwa...)
	if lib != "" {
		var hitLib *Library
		for i := range elibs {
			if elibs[i].Name == lib {
				hitLib = &elibs[i]
				break
			}
		}
		if hitLib == nil {
			return 400, map[string]any{"error": "bad lib"}
		}
		where = append(where, "Path like ?")
		args = append(args, strings.TrimRight(hitLib.Path, "/")+"/%")
	}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(Name like ? or Path like ?)")
		args = append(args, like, like)
	}
	w := strings.Join(where, " and ")
	db, err := s.embyDB()
	if err != nil {
		return 500, map[string]any{"error": err.Error()}
	}
	var total int64
	db.QueryRow("select count(*) from MediaItems where "+w, args...).Scan(&total)
	rows, err := queryMaps(db, "select Id, Name, Path, Images, Overview, ProductionYear, PremiereDate from MediaItems where "+w+
		" order by Name limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		return 500, map[string]any{"error": err.Error()}
	}
	mp := map[string][]any{}
	if s.mdcEnabled() {
		mp = s.mdcDirMap()
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		path := mapStr(r, "Path")
		folder := pyDirname(s.embyHost(path))
		hasNfo, hasPosterFile := false, false
		if ents, err := os.ReadDir(folder); err == nil {
			for _, e := range ents {
				low := strings.ToLower(e.Name())
				if strings.HasSuffix(low, ".nfo") {
					hasNfo = true
				}
				if strings.Contains(low, "poster") {
					hasPosterFile = true
				}
			}
		}
		var mdcID any
		mdcNumber := ""
		if m := mp[filepath.Clean(folder)]; m != nil {
			mdcID = m[0]
			mdcNumber = store.PyStr(m[1])
		}
		img := mapStr(r, "Images")
		overview := mapStr(r, "Overview")
		items = append(items, map[string]any{
			"id": mapStr(r, "Id"), "name": mapStr(r, "Name"), "path": path, "folder": folder,
			"lib":          s.libOfPath(path, elibs),
			"has_poster":   strings.Contains(img, "Primary"),
			"has_overview": strings.TrimSpace(overview) != "",
			"has_nfo":      hasNfo, "has_poster_file": hasPosterFile,
			"mdc_id": mdcID, "mdc_number": mdcNumber,
			"poster": "/api/emby/poster?id=" + mapStr(r, "Id"),
		})
	}
	payload := store.JSONBytes(map[string]any{"total": total, "page": page, "size": size, "items": items, "sid": s.embyServerID()})
	s.itemsC.Put(ck, payload)
	return 200, rawJSON(payload)
}

// ---- mdc_dir_map / mdc task ----

func (s *Server) mdcDirMap() map[string][]any {
	if v, ok := s.mdcDirs.Get(); ok {
		return v
	}
	mp := map[string][]any{}
	const P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	if db, err := s.mdcDB(); err == nil {
		if rows, err := queryMaps(db, "select id, target_path, number from task where status=2 and target_path like ?", P+"%"); err == nil {
			for _, r := range rows {
				d := strings.Replace(store.SlashDir(mapStr(r, "target_path")), P, s.cfg.EmbyMediaHost+"R+18/JAV/", 1)
				id, _ := mapInt64(r, "id")
				mp[filepath.Clean(d)] = []any{id, mapStr(r, "number")}
			}
		}
	}
	s.mdcDirs.Set(mp)
	return mp
}

func (s *Server) invalidateMdcDirs() {
	s.mdcDirs.Invalidate()
}

func (s *Server) mdcTask(tid string) (any, error) {
	status, _, b, err := s.fetch("GET", strings.TrimRight(s.cfg.MdcAPI, "/")+"/api/tasks/"+tid, nil, nil, 15*time.Second, s.apiClient)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, &statusError{Code: status, Body: b}
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// ---- Emby posters/images ----

// embyPosterBytes returns poster bytes and, when served from a local file, its path
// (local files are streamed with Cache-Control max-age=3600 like the Python _file()).

func (s *Server) embyPosterBytes(iid string) ([]byte, string) {
	if row := s.itemRow(iid); row != nil {
		if hp := s.imagesLocal(row)["Primary"]; hp != "" && store.FileExists(hp) {
			if b, err := os.ReadFile(hp); err == nil {
				return b, hp
			}
		}
		folder := pyDirname(s.mediaHostFile(mapStr(row, "Path")))
		if folder != "" && store.DirExists(folder) {
			if ents, err := os.ReadDir(folder); err == nil {
				names := make([]string, 0, len(ents))
				for _, e := range ents {
					names = append(names, e.Name())
				}
				if p := nfopkg.FindPoster(folder, names); p != "" && store.FileExists(p) {
					if b, err := os.ReadFile(p); err == nil {
						return b, p
					}
				}
			}
		}
	}
	if _, b, err := s.embyAPI("GET", "/Items/"+iid+"/Images/Primary",
		url.Values{"maxHeight": {"420"}, "quality": {"90"}}, nil, 10*time.Second); err == nil && len(b) > 0 {
		return b, ""
	}
	return nil, ""
}

// embyImageBytes returns backdrop/poster bytes (and the local path when local), falling back to the Emby API.

func (s *Server) embyImageBytes(iid, kind string) ([]byte, string) {
	if row := s.itemRow(iid); row != nil {
		imgs := s.imagesLocal(row)
		hp := imgs["Backdrop"]
		keys := []string{"fanart", "backdrop", "thumb"}
		if kind == "poster" {
			hp = imgs["Primary"]
			keys = []string{"poster", "folder", "cover"}
		}
		if hp == "" {
			folder := pyDirname(s.mediaHostFile(mapStr(row, "Path")))
			hp = nfopkg.FindArt(folder, keys)
		}
		if hp != "" && store.FileExists(hp) {
			if b, err := os.ReadFile(hp); err == nil {
				return b, hp
			}
		}
	}
	kindName := "Backdrop"
	if kind == "poster" {
		kindName = "Primary"
	}
	if _, b, err := s.embyAPI("GET", "/Items/"+iid+"/Images/"+kindName,
		url.Values{"maxHeight": {"720"}, "quality": {"85"}}, nil, 10*time.Second); err == nil && len(b) > 0 {
		return b, ""
	}
	return nil, ""
}

package server

import (
	"database/sql"
	"encoding/json"
	"mma/internal/scraper"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (s *Server) scrapeDataDir() string {
	if d := strings.TrimSpace(s.cfgSnap().DataDir); d != "" {
		return d
	}
	return filepath.Join(s.cfgSnap().AppDir, "data")
}

func (s *Server) scrapeArtworkPath(pub, kind string) string {
	if pub == "" || kind == "" {
		return ""
	}
	p := filepath.Join(s.scrapeDataDir(), "artwork", pub+"-"+kind+".jpg")
	if st, err := os.Stat(p); err == nil && st.Size() > 0 {
		return p
	}
	return ""
}

func scrapeKindFor(it map[string]any) string {
	rel := strings.ToLower(mapStr(it, "rel_dir"))
	if mapInt64Must(it, "season_no") > 0 || strings.TrimSpace(mapStr(it, "series_key")) != "" {
		return "tv"
	}
	if regexp.MustCompile(`s\d{1,2}e\d{1,3}`).MatchString(rel) || regexp.MustCompile(`season[ ._-]?\d+`).MatchString(rel) {
		return "tv"
	}
	return "movie"
}

// applyOverrideTx re-applies a saved TMDB override onto an item after a scan.
// Only empty fields are filled; existing metadata and folder artwork win.
func (s *Server) applyOverrideTx(tx *sql.Tx, itemID int64) error {
	var title, original, overview, studio, runtime, genres, actors, poster, backdrop string
	var year, premiere int64
	err := tx.QueryRow(`select coalesce(title,''), coalesce(original,''), coalesce(overview,''),
		coalesce(year,0), coalesce(premiere_date,0), coalesce(studio,''), coalesce(runtime,''),
		coalesce(genres,''), coalesce(actors,''), coalesce(poster_file,''), coalesce(backdrop_file,'')
		from item_override where item_id=?`, itemID).Scan(&title, &original, &overview, &year, &premiere, &studio, &runtime, &genres, &actors, &poster, &backdrop)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_ = backdrop
	_, err = tx.Exec(`update item set
		title = case when coalesce(title,'')='' then ? else title end,
		original = case when coalesce(original,'')='' then ? else original end,
		overview = case when coalesce(overview,'')='' then ? else overview end,
		year = case when coalesce(year,0)=0 then ? else year end,
		premiere_date = case when coalesce(premiere_date,0)=0 then ? else premiere_date end,
		studio = case when coalesce(studio,'')='' then ? else studio end,
		runtime = case when coalesce(runtime,'')='' then ? else runtime end,
		genres = case when coalesce(genres,'') in ('','[]') then ? else genres end,
		actors = case when coalesce(actors,'') in ('','[]') then ? else actors end,
		has_poster = case when coalesce(has_poster,0)=0 and ?<>'' then 1 else has_poster end,
		has_overview = case when coalesce(has_overview,0)=0 and ?<>'' then 1 else has_overview end,
		poster_ver = case when coalesce(has_poster,0)=0 and ?<>'' then poster_ver+1 else poster_ver end,
		updated_at = ?
		where id=?`,
		title, original, overview, year, premiere, studio, runtime, genres, actors,
		poster, overview, poster, time.Now().Unix(), itemID)
	return err
}

func parseTMDBDate(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	for _, layout := range []string{"2006-01-02", "2006-01"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func jsonNames(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// scrapeItemTMDB fills missing metadata for one non-MDC (mainstream) item
// from TMDB. Adult/MDC libraries are rejected: those stay on MDCNG.
func (s *Server) scrapeItemTMDB(it map[string]any) (map[string]any, int, string) {
	c := s.catUsable()
	if c == nil || c.db == nil {
		return nil, 503, "catalog not ready"
	}
	if elig, _, _ := s.mdcItemState(it); elig {
		return nil, 400, "TMDB 刮削只针对正经库（MDC 库请用 MDCNG）"
	}
	if strings.TrimSpace(s.cfgSnap().TmdbAPIKey) == "" {
		return nil, 400, "未配置 TMDB API Key"
	}
	itemID := mapInt64Must(it, "id")
	if itemID == 0 {
		return nil, 500, "条目缺少 id"
	}
	relDir := mapStr(it, "rel_dir")
	title := strings.TrimSpace(mapStr(it, "title"))
	if title == "" {
		title = filepath.Base(strings.TrimRight(relDir, "/"))
	}
	year := int(mapInt64Must(it, "year"))
	if year == 0 {
		year = scraper.YearOf(title + " " + relDir)
	}
	kind := scrapeKindFor(it)

	tmdb := scraper.NewTMDB(s.cfgSnap().TmdbAPIKey, s.cfgSnap().TmdbLanguage, s.cfgSnap().TmdbBaseURL, s.cfgSnap().TmdbImageBase)
	cands := scraper.SearchCandidates(title, relDir)
	kindOrder := []string{kind, "movie", "tv"}
	if kind == "movie" {
		kindOrder = []string{"movie", "tv"}
	} else {
		kindOrder = []string{"tv", "movie"}
	}
	var hit *scraper.TMDBSearchResult
	hitKind := kind
	var searchErr error
	years := []int{year, 0}
	if year == 0 {
		years = []int{0}
	}
	for _, k := range kindOrder {
		for _, cand := range cands {
			for _, y := range years {
				res, err := tmdb.Search(k, cand, y)
				if err != nil {
					searchErr = err
					continue
				}
				if p := scraper.PickResult(res, title, year); p != nil {
					hit, hitKind = p, k
					break
				}
				if p := scraper.PickResult(res, cand, year); p != nil {
					hit, hitKind = p, k
					break
				}
			}
			if hit != nil {
				break
			}
		}
		if hit != nil {
			break
		}
	}
	if hit == nil {
		msg := "TMDB 未找到匹配"
		if searchErr != nil {
			msg = "TMDB 请求失败: " + searchErr.Error()
		}
		return nil, 404, msg
	}
	detail, err := tmdb.Detail(hitKind, hit.ID)
	if err != nil {
		return nil, 502, "TMDB 详情获取失败: " + err.Error()
	}
	warnings := []string{}
	posterPath := detail.PosterPath
	if posterPath == "" {
		posterPath = hit.PosterPath
	}
	backdropPath := detail.BackdropPath
	if backdropPath == "" {
		backdropPath = hit.BackdropPath
	}
	pub := mapStr(it, "public_id")
	if pub == "" {
		pub = mapStr(it, "pub")
	}
	posterFile := ""
	backdropFile := ""
	hasPoster := mapInt64Must(it, "has_poster") > 0 || s.catArtworkPath(pub, "poster") != ""
	hasBackdrop := s.catArtworkPath(pub, "backdrop") != ""
	artDir := filepath.Join(s.scrapeDataDir(), "artwork")
	if !hasPoster && posterPath != "" {
		if err := tmdb.Download(posterPath, "w500", filepath.Join(artDir, pub+"-poster.jpg")); err != nil {
			warnings = append(warnings, "海报下载失败: "+err.Error())
		} else {
			posterFile = pub + "-poster.jpg"
		}
	}
	if !hasBackdrop && backdropPath != "" {
		if err := tmdb.Download(backdropPath, "w1280", filepath.Join(artDir, pub+"-backdrop.jpg")); err != nil {
			warnings = append(warnings, "背景图下载失败: "+err.Error())
		} else {
			backdropFile = pub + "-backdrop.jpg"
		}
	}
	genreNames := make([]string, 0, len(detail.Genres))
	for _, g := range detail.Genres {
		if n := strings.TrimSpace(g.Name); n != "" {
			genreNames = append(genreNames, n)
		}
	}
	actorNames := make([]string, 0, 10)
	for i, a := range detail.Credits.Cast {
		if i >= 10 {
			break
		}
		if n := strings.TrimSpace(a.Name); n != "" {
			actorNames = append(actorNames, n)
		}
	}
	studioParts := []string{}
	for _, comp := range detail.ProductionCompanies {
		if n := strings.TrimSpace(comp.Name); n != "" {
			studioParts = append(studioParts, n)
		}
		if len(studioParts) >= 3 {
			break
		}
	}
	if len(studioParts) == 0 {
		for _, nw := range detail.Networks {
			if n := strings.TrimSpace(nw.Name); n != "" {
				studioParts = append(studioParts, n)
			}
			if len(studioParts) >= 3 {
				break
			}
		}
	}
	date := detail.Date()
	if date == "" {
		date = hit.Date()
	}
	yr := scraper.YearOf(date)
	if yr == 0 {
		yr = year
	}
	premiere := parseTMDBDate(date)
	runtimeMin := detail.Runtime
	if runtimeMin == 0 && len(detail.EpisodeRunTime) > 0 {
		runtimeMin = detail.EpisodeRunTime[0]
	}
	runtimeStr := ""
	if runtimeMin > 0 {
		runtimeStr = strconv.Itoa(runtimeMin)
	}
	overview := strings.TrimSpace(detail.Overview)
	if overview == "" {
		overview = strings.TrimSpace(hit.Overview)
	}
	orig := strings.TrimSpace(detail.Original())
	displayTitle := strings.TrimSpace(detail.DisplayName())
	if displayTitle == "" {
		displayTitle = strings.TrimSpace(hit.DisplayName())
	}
	now := time.Now().Unix()
	genresJSON := jsonNames(genreNames)
	actorsJSON := jsonNames(actorNames)
	studio := strings.Join(studioParts, " / ")

	scrapeDir := filepath.Join(s.scrapeDataDir(), "scrape")
	if err := os.MkdirAll(scrapeDir, 0o755); err != nil {
		return nil, 500, "创建刮削目录失败: " + err.Error()
	}
	record := map[string]any{
		"public_id":     pub,
		"kind":          hitKind,
		"tmdb_id":       hit.ID,
		"title":         displayTitle,
		"original":      orig,
		"overview":      overview,
		"year":          yr,
		"premiere_date": premiere,
		"studio":        studio,
		"runtime":       runtimeStr,
		"genres":        genreNames,
		"actors":        actorNames,
		"poster_path":   posterPath,
		"backdrop_path": backdropPath,
		"fetched_at":    now,
		"detail":        detail,
	}
	if b, err := json.MarshalIndent(record, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(scrapeDir, pub+".json"), b, 0o644)
	}

	tx, err := c.db.Begin()
	if err != nil {
		return nil, 500, "数据库事务失败"
	}
	defer tx.Rollback()
	_, err = tx.Exec(`insert into item_override(item_id, public_id, kind, tmdb_id, title, original, overview, year, premiere_date, studio, runtime, genres, actors, poster_file, backdrop_file, updated_at)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		on conflict(item_id) do update set
			public_id=excluded.public_id, kind=excluded.kind, tmdb_id=excluded.tmdb_id,
			title=excluded.title, original=excluded.original, overview=excluded.overview,
			year=excluded.year, premiere_date=excluded.premiere_date, studio=excluded.studio,
			runtime=excluded.runtime, genres=excluded.genres, actors=excluded.actors,
			poster_file=excluded.poster_file, backdrop_file=excluded.backdrop_file, updated_at=excluded.updated_at`,
		itemID, pub, hitKind, hit.ID, displayTitle, orig, overview, yr, premiere, studio, runtimeStr, genresJSON, actorsJSON, posterFile, backdropFile, now)
	if err != nil {
		return nil, 500, "保存刮削结果失败: " + err.Error()
	}
	if err := s.applyOverrideTx(tx, itemID); err != nil {
		return nil, 500, "应用刮削结果失败: " + err.Error()
	}
	if err := tx.Commit(); err != nil {
		return nil, 500, "提交刮削结果失败"
	}
	c.invalidateItemsCache()
	s.invalidateStats()
	s.gapCacheClear()

	filled := []string{}
	if strings.TrimSpace(mapStr(it, "overview")) == "" && overview != "" {
		filled = append(filled, "overview")
	}
	if mapInt64Must(it, "year") == 0 && yr > 0 {
		filled = append(filled, "year")
	}
	if mapInt64Must(it, "premiere_date") == 0 && premiere > 0 {
		filled = append(filled, "premiere_date")
	}
	if strings.TrimSpace(mapStr(it, "studio")) == "" && studio != "" {
		filled = append(filled, "studio")
	}
	if strings.TrimSpace(mapStr(it, "runtime")) == "" && runtimeStr != "" {
		filled = append(filled, "runtime")
	}
	if strings.TrimSpace(mapStr(it, "original")) == "" && orig != "" {
		filled = append(filled, "original")
	}
	if g := strings.TrimSpace(mapStr(it, "genres")); (g == "" || g == "[]") && len(genreNames) > 0 {
		filled = append(filled, "genres")
	}
	if a := strings.TrimSpace(mapStr(it, "actors")); (a == "" || a == "[]") && len(actorNames) > 0 {
		filled = append(filled, "actors")
	}
	if !hasPoster && (posterFile != "" || s.scrapeArtworkPath(pub, "poster") != "") {
		filled = append(filled, "poster")
	}
	if !hasBackdrop && (backdropFile != "" || s.scrapeArtworkPath(pub, "backdrop") != "") {
		filled = append(filled, "backdrop")
	}
	return map[string]any{
		"ok":       true,
		"item":     pub,
		"kind":     hitKind,
		"tmdb_id":  hit.ID,
		"matched":  map[string]any{"title": displayTitle, "year": yr, "kind": hitKind, "tmdb_id": hit.ID},
		"filled":   filled,
		"poster":   posterFile != "",
		"backdrop": backdropFile != "",
		"warnings": warnings,
	}, 200, ""
}

// handleItemScrape handles POST /api/item/scrape {id}.
func (s *Server) handleItemScrape(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	c := s.catUsable()
	if c == nil || c.db == nil {
		writeErr(w, 503, "catalog not ready")
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeErr(w, 413, "请求过大")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "请求格式错误")
		return
	}
	id := orEmpty(req["id"])
	if id == "" {
		writeErr(w, 400, "缺少 id")
		return
	}
	it := s.catItemByPublic(id)
	if it == nil {
		writeErr(w, 404, "未找到条目")
		return
	}
	resp, code, msg := s.scrapeItemTMDB(it)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, resp)
}

func (s *Server) itemScrapeForBatch(pub string) (int, string) {
	it := s.catItemByPublic(pub)
	if it == nil {
		return 0, "条目不存在"
	}
	resp, code, msg := s.scrapeItemTMDB(it)
	if code != 200 {
		return 0, msg
	}
	if arr, ok := resp["filled"].([]string); ok {
		return len(arr), ""
	}
	return 0, ""
}

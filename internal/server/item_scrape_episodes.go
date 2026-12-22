package server

import (
	"database/sql"
	"fmt"
	"mma/internal/scraper"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// applyEpisodeOverrideTx re-applies saved TMDB episode overrides onto one
// media_file row after a scan. Only empty title/plot fields are filled, so
// local NFO metadata always wins.
func (s *Server) applyEpisodeOverrideTx(tx *sql.Tx, mediaFileID int64) error {
	var title, plot string
	err := tx.QueryRow(`select coalesce(title,''), coalesce(plot,'') from episode_override where media_file_id=?`, mediaFileID).Scan(&title, &plot)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`update media_file set
		ep_title = case when coalesce(ep_title,'')='' then ? else ep_title end,
		ep_plot = case when coalesce(ep_plot,'')='' then ? else ep_plot end
		where id=?`, title, plot, mediaFileID)
	return err
}

type episodeScrapeResult struct {
	Item     string         `json:"item"`
	TMDBID   int64          `json:"tmdb_id"`
	Matched  map[string]any `json:"matched,omitempty"`
	Seasons  []int          `json:"seasons"`
	Episodes int            `json:"episodes"`
	Filled   int            `json:"filled"`
	Existing int            `json:"existing"`
	Missing  int            `json:"missing"`
	Warnings []string       `json:"warnings"`
}

// findTMDBTV searches TMDB for the TV show matching this catalog item.
func (s *Server) findTMDBTV(tmdb *scraper.TMDB, it map[string]any) (*scraper.TMDBSearchResult, error) {
	relDir := mapStr(it, "rel_dir")
	title := strings.TrimSpace(mapStr(it, "title"))
	if title == "" {
		title = filepath.Base(strings.TrimRight(relDir, "/"))
	}
	year := int(mapInt64Must(it, "year"))
	if year == 0 {
		year = scraper.YearOf(title + " " + relDir)
	}
	years := []int{year, 0}
	if year == 0 {
		years = []int{0}
	}
	cands := scraper.SearchCandidates(title, relDir)
	var lastErr error
	for _, cand := range cands {
		for _, y := range years {
			res, err := tmdb.Search("tv", cand, y)
			if err != nil {
				lastErr = err
				continue
			}
			if p := scraper.PickResult(res, title, year); p != nil {
				return p, nil
			}
			if p := scraper.PickResult(res, cand, year); p != nil {
				return p, nil
			}
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}

// scrapeItemEpisodes fills missing episode title/plot from TMDB season data.
// Only non-MDC (mainstream) libraries are eligible. Existing NFO values win.
func (s *Server) scrapeItemEpisodes(it map[string]any) (episodeScrapeResult, int, string) {
	res := episodeScrapeResult{Warnings: []string{}, Seasons: []int{}}
	c := s.catUsable()
	if c == nil || c.db == nil {
		return res, 503, "catalog not ready"
	}
	if strings.TrimSpace(s.cfg.TmdbAPIKey) == "" {
		return res, 400, "未配置 TMDB API Key"
	}
	pub := mapStr(it, "public_id")
	if pub == "" {
		pub = mapStr(it, "pub")
	}
	itemID := mapInt64Must(it, "id")
	if itemID == 0 {
		return res, 500, "条目缺少 id"
	}
	res.Item = pub
	tmdb := scraper.NewTMDB(s.cfg.TmdbAPIKey, s.cfg.TmdbLanguage, s.cfg.TmdbBaseURL, s.cfg.TmdbImageBase)

	var showID int64
	var showTitle string
	// Reuse a previously scraped show match when available.
	var ovKind string
	var ovID int64
	if err := c.db.QueryRow(`select coalesce(kind,''), coalesce(tmdb_id,0) from item_override where item_id=?`, itemID).Scan(&ovKind, &ovID); err == nil {
		if ovKind == "tv" && ovID > 0 {
			showID = ovID
			showTitle = mapStr(it, "title")
		}
	}
	if showID == 0 {
		hit, err := s.findTMDBTV(tmdb, it)
		if err != nil {
			return res, 502, "TMDB 请求失败: " + err.Error()
		}
		if hit == nil {
			return res, 404, "TMDB 未找到匹配剧集"
		}
		showID = int64(hit.ID)
		showTitle = hit.DisplayName()
	}
	res.TMDBID = showID
	res.Matched = map[string]any{"title": showTitle, "tmdb_id": showID, "kind": "tv"}

	type mfRow struct {
		id       int64
		seasonNo int
		epNo     int
		title    string
		plot     string
	}
	rows, err := c.db.Query(`select id, coalesce(season_no,0), coalesce(episode_no,0), coalesce(ep_title,''), coalesce(ep_plot,'')
		from media_file where item_id=? and (coalesce(season_no,0)>0 or coalesce(episode_no,0)>0) order by season_no, episode_no, id`, itemID)
	if err != nil {
		return res, 500, "读取分集失败: " + err.Error()
	}
	files := []mfRow{}
	itemSeason := int(mapInt64Must(it, "season_no"))
	for rows.Next() {
		var f mfRow
		if err := rows.Scan(&f.id, &f.seasonNo, &f.epNo, &f.title, &f.plot); err != nil {
			continue
		}
		if f.seasonNo <= 0 {
			f.seasonNo = itemSeason
		}
		if f.seasonNo <= 0 {
			f.seasonNo = 1
		}
		files = append(files, f)
	}
	rows.Close()
	if len(files) == 0 {
		return res, 400, "该条目没有分集文件"
	}

	seasonSet := map[int]bool{}
	for _, f := range files {
		if f.epNo > 0 {
			seasonSet[f.seasonNo] = true
		}
	}
	seasons := make([]int, 0, len(seasonSet))
	for se := range seasonSet {
		seasons = append(seasons, se)
	}
	sort.Ints(seasons)
	res.Seasons = seasons
	if len(seasons) == 0 {
		return res, 400, "该条目没有带集号的分集"
	}

	type epKey struct{ season, ep int }
	epMap := map[epKey]scraper.TMDBEpisode{}
	fetched := 0
	for _, se := range seasons {
		sd, err := tmdb.Season(int(showID), se)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("第 %d 季获取失败: %v", se, err))
			continue
		}
		fetched++
		for _, ep := range sd.Episodes {
			epMap[epKey{se, ep.EpisodeNumber}] = ep
		}
	}
	if fetched == 0 {
		msg := "TMDB 分集获取失败"
		if len(res.Warnings) > 0 {
			msg += ": " + res.Warnings[0]
		}
		return res, 502, msg
	}

	tx, err := c.db.Begin()
	if err != nil {
		return res, 500, "数据库事务失败"
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for _, f := range files {
		if f.epNo <= 0 {
			continue
		}
		ep, ok := epMap[epKey{f.seasonNo, f.epNo}]
		if !ok {
			res.Missing++
			continue
		}
		epName := strings.TrimSpace(ep.Name)
		epPlot := strings.TrimSpace(ep.Overview)
		fillTitle := strings.TrimSpace(f.title) == "" && epName != ""
		fillPlot := strings.TrimSpace(f.plot) == "" && epPlot != ""
		if !fillTitle && !fillPlot {
			if strings.TrimSpace(f.plot) == "" && epPlot == "" {
				res.Missing++
			} else {
				res.Existing++
			}
			continue
		}
		_, err := tx.Exec(`insert into episode_override(media_file_id, item_id, public_id, season_no, episode_no, title, plot, updated_at)
			values(?,?,?,?,?,?,?,?)
			on conflict(media_file_id) do update set
				item_id=excluded.item_id, public_id=excluded.public_id,
				season_no=excluded.season_no, episode_no=excluded.episode_no,
				title=case when excluded.title<>'' then excluded.title else episode_override.title end,
				plot=case when excluded.plot<>'' then excluded.plot else episode_override.plot end,
				updated_at=excluded.updated_at`,
			f.id, itemID, pub, f.seasonNo, f.epNo, epName, epPlot, now)
		if err != nil {
			res.Warnings = append(res.Warnings, "保存分集覆盖失败: "+err.Error())
			continue
		}
		if err := s.applyEpisodeOverrideTx(tx, f.id); err != nil {
			res.Warnings = append(res.Warnings, "应用分集覆盖失败: "+err.Error())
			continue
		}
		res.Filled++
	}
	if err := tx.Commit(); err != nil {
		return res, 500, "提交分集刮削失败"
	}
	if res.Filled > 0 {
		c.invalidateItemsCache()
		s.invalidateStats()
		s.gapCacheClear()
	}
	res.Episodes = len(files)
	return res, 200, ""
}

func (s *Server) episodeFillForBatch(pub string) (int, string) {
	it := s.catItemByPublic(pub)
	if it == nil {
		return 0, "条目不存在"
	}
	res, code, msg := s.scrapeItemEpisodes(it)
	if code != 200 {
		return 0, msg
	}
	return res.Filled, ""
}

// handleItemScrapeEpisodes handles POST /api/item/scrape/episodes {id}.
func (s *Server) handleItemScrapeEpisodes(w http.ResponseWriter, r *http.Request) {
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
	if elig, _, _ := s.mdcItemState(it); elig {
		writeErr(w, 400, "TMDB 分集刮削只针对正经库（MDC 库请用 MDCNG）")
		return
	}
	res, code, msg := s.scrapeItemEpisodes(it)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":       true,
		"item":     res.Item,
		"tmdb_id":  res.TMDBID,
		"matched":  res.Matched,
		"seasons":  res.Seasons,
		"episodes": res.Episodes,
		"filled":   res.Filled,
		"existing": res.Existing,
		"missing":  res.Missing,
		"warnings": res.Warnings,
	})
}

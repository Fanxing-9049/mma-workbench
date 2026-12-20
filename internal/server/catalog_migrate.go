package server

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const catalogDerivedVersion = "2"

var catSeriesSeasonSuffix = regexp.MustCompile(`(?i)\s*(?:第\s*[0-9一二三四五六七八九十百]+\s*季|season\s*\d+|s\d{1,3})\s*$`)

// catalogSeriesKey normalizes a title into a stable key shared by all seasons
// of the same show. Season suffixes are stripped so "某剧 第二季" and "某剧"
// group together.
func catalogSeriesKey(title, relDir string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		base := strings.TrimSpace(filepath.Base(filepath.ToSlash(relDir)))
		if base == "." || base == "/" {
			return ""
		}
		s = base
	}
	s = strings.ToLower(s)
	s = catSeriesSeasonSuffix.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

// catalogSeriesTitle picks the show folder name for items inside a Season N
// directory so all seasons share the same series identity even when an NFO
// title is just "第 1 季".
func catalogSeriesTitle(title, relDir string) string {
	p := filepath.ToSlash(strings.TrimSpace(relDir))
	base := filepath.Base(p)
	if base != "." && base != "/" && isSeasonFolderName(base) {
		parent := filepath.Base(filepath.Dir(p))
		if parent != "." && parent != "/" && parent != "" {
			return parent
		}
	}
	return title
}

func catalogSeriesKeyForItem(title, relDir string) string {
	return catalogSeriesKey(catalogSeriesTitle(title, relDir), relDir)
}

func catalogTableHasColumn(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query("pragma table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func catalogAddColumn(db *sql.DB, table, col, decl string) error {
	ok, err := catalogTableHasColumn(db, table, col)
	if err != nil || ok {
		return err
	}
	_, err = db.Exec(fmt.Sprintf("alter table %s add column %s %s", table, col, decl))
	return err
}

// ensureCatalogV2Schema upgrades older catalog databases in place. It is
// idempotent and runs before the catalog becomes usable.
func ensureCatalogV2Schema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	cols := []struct{ table, col, decl string }{
		{"item", "series_key", "TEXT DEFAULT ''"},
		{"item", "season_no", "INTEGER DEFAULT 0"},
		{"item", "episode_no", "INTEGER DEFAULT 0"},
		{"media_file", "season_no", "INTEGER DEFAULT 0"},
		{"media_file", "episode_no", "INTEGER DEFAULT 0"},
		{"media_file", "strm_url", "TEXT DEFAULT ''"},
	}
	for _, c := range cols {
		if err := catalogAddColumn(db, c.table, c.col, c.decl); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.col, err)
		}
	}
	for _, q := range []string{
		"CREATE INDEX IF NOT EXISTS idx_cat_item_series ON item(series_key, season_no)",
		"CREATE INDEX IF NOT EXISTS idx_cat_file_episode ON media_file(item_id, season_no, episode_no)",
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	var ver string
	_ = db.QueryRow("select v from meta where k='catalog_derived_version'").Scan(&ver)
	if ver == catalogDerivedVersion {
		return nil
	}
	return backfillCatalogDerived(db)
}

// backfillCatalogDerived fills series_key/season_no/episode_no for databases
// created before those columns existed. It runs once and records a version.
func backfillCatalogDerived(db *sql.DB) error {
	type itemRow struct {
		id       int64
		title    string
		relDir   string
		seasonNo int
		series   string
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("select id, coalesce(title,''), coalesce(rel_dir,'') from item")
	if err != nil {
		return err
	}
	var items []itemRow
	for rows.Next() {
		var r itemRow
		if err := rows.Scan(&r.id, &r.title, &r.relDir); err != nil {
			rows.Close()
			return err
		}
		if se, ok := catalogFolderSeason(filepath.ToSlash(r.relDir) + "/x"); ok {
			r.seasonNo = se
		}
		r.series = catalogSeriesKeyForItem(r.title, r.relDir)
		items = append(items, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	updItem, err := tx.Prepare("update item set series_key=?, season_no=?, episode_no=? where id=?")
	if err != nil {
		return err
	}
	for _, r := range items {
		if _, err := updItem.Exec(r.series, r.seasonNo, 0, r.id); err != nil {
			updItem.Close()
			return err
		}
	}
	updItem.Close()

	type fileRow struct {
		id       int64
		relPath  string
		itemSeas int
	}
	frows, err := tx.Query("select mf.id, coalesce(mf.rel_path,''), coalesce(i.season_no,0) from media_file mf join item i on i.id=mf.item_id")
	if err != nil {
		return err
	}
	var files []fileRow
	for frows.Next() {
		var r fileRow
		if err := frows.Scan(&r.id, &r.relPath, &r.itemSeas); err != nil {
			frows.Close()
			return err
		}
		files = append(files, r)
	}
	frows.Close()
	if err := frows.Err(); err != nil {
		return err
	}
	updFile, err := tx.Prepare("update media_file set season_no=?, episode_no=? where id=?")
	if err != nil {
		return err
	}
	for _, r := range files {
		se, ep := 0, 0
		if s, e, ok := catalogEpisodeInfoLoose(r.relPath); ok {
			se, ep = s, e
		}
		if r.itemSeas > 0 {
			se = r.itemSeas
		}
		if _, err := updFile.Exec(se, ep, r.id); err != nil {
			updFile.Close()
			return err
		}
	}
	updFile.Close()
	if _, err := tx.Exec("insert into meta(k,v) values('catalog_derived_version',?) on conflict(k) do update set v=excluded.v", catalogDerivedVersion); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

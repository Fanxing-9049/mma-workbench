package catalog

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const SchemaBase = `
CREATE TABLE IF NOT EXISTS library(
  id INTEGER PRIMARY KEY,
  name TEXT UNIQUE NOT NULL,
  source TEXT,
  root_path TEXT,
  host_root TEXT,
  enabled INTEGER DEFAULT 1,
  created_at INTEGER
);
CREATE TABLE IF NOT EXISTS item(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  public_id TEXT UNIQUE NOT NULL,
  library_id INTEGER NOT NULL,
  rel_dir TEXT NOT NULL,
  title TEXT,
  sort_title TEXT,
  num TEXT,
  year INTEGER DEFAULT 0,
  premiere_date INTEGER DEFAULT 0,
  studio TEXT,
  runtime TEXT,
  overview TEXT,
  tags TEXT,
  genres TEXT,
  actors TEXT,
  original TEXT,
  series TEXT,
  series_key TEXT DEFAULT '',
  season_no INTEGER DEFAULT 0,
  episode_no INTEGER DEFAULT 0,
  label TEXT,
  publisher TEXT,
  date_created INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  nfo_mtime INTEGER DEFAULT 0,
  has_poster INTEGER DEFAULT 0,
  has_overview INTEGER DEFAULT 0,
  poster_ver INTEGER DEFAULT 1,
  deleted_at INTEGER DEFAULT 0,
  UNIQUE(library_id, rel_dir)
);
CREATE INDEX IF NOT EXISTS idx_cat_item_lib_date ON item(library_id, date_created DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_cat_item_del_date ON item(deleted_at, date_created DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_cat_item_num ON item(num);
CREATE INDEX IF NOT EXISTS idx_cat_item_sort ON item(library_id, sort_title);
CREATE INDEX IF NOT EXISTS idx_cat_item_lib_sort ON item(library_id, deleted_at, sort_title, id);
CREATE INDEX IF NOT EXISTS idx_cat_item_del_sort ON item(deleted_at, sort_title, id);
CREATE INDEX IF NOT EXISTS idx_cat_item_flags ON item(deleted_at, library_id, has_poster, has_overview);
CREATE INDEX IF NOT EXISTS idx_cat_item_pub ON item(public_id);
CREATE TABLE IF NOT EXISTS media_file(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER NOT NULL,
  rel_path TEXT NOT NULL,
  host_path TEXT,
  kind TEXT,
  size INTEGER DEFAULT 0,
  mtime INTEGER DEFAULT 0,
  width INTEGER DEFAULT 0,
  height INTEGER DEFAULT 0,
  container TEXT,
  version_label TEXT,
  season_no INTEGER DEFAULT 0,
  episode_no INTEGER DEFAULT 0,
  is_primary INTEGER DEFAULT 0,
  has_sub INTEGER DEFAULT 0,
  strm_url TEXT DEFAULT '',
  ep_title TEXT DEFAULT '',
  ep_plot TEXT DEFAULT '',
  ep_still TEXT DEFAULT '',
  UNIQUE(item_id, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_cat_file_item ON media_file(item_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_cat_file_path ON media_file(host_path);
CREATE INDEX IF NOT EXISTS idx_cat_file_strm_url ON media_file(strm_url);
CREATE TABLE IF NOT EXISTS subtitle(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  media_file_id INTEGER NOT NULL,
  rel_path TEXT NOT NULL,
  lang TEXT,
  label TEXT,
  format TEXT,
  mtime INTEGER DEFAULT 0,
  UNIQUE(media_file_id, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_cat_sub_file ON subtitle(media_file_id);
CREATE TABLE IF NOT EXISTS artwork(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER NOT NULL,
  kind TEXT NOT NULL,
  rel_path TEXT,
  mtime INTEGER DEFAULT 0,
  UNIQUE(item_id, kind, rel_path)
);
CREATE INDEX IF NOT EXISTS idx_cat_art_item ON artwork(item_id);
CREATE TABLE IF NOT EXISTS play_progress(
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  position_ms INTEGER DEFAULT 0,
  duration_ms INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_cat_progress_time ON play_progress(user_key, updated_at DESC);
CREATE TABLE IF NOT EXISTS play_history(
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  position_ms INTEGER DEFAULT 0,
  last_event TEXT DEFAULT 'progress',
  play_count INTEGER DEFAULT 1,
  last_played_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_cat_history_time ON play_history(user_key, last_played_at DESC);
CREATE TABLE IF NOT EXISTS lib_stat(
  library_id INTEGER PRIMARY KEY,
  total INTEGER DEFAULT 0,
  no_poster INTEGER DEFAULT 0,
  no_overview INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS scan_dir(
  library_id INTEGER NOT NULL,
  rel_dir TEXT NOT NULL,
  dir_mtime INTEGER DEFAULT 0,
  last_scan_at INTEGER DEFAULT 0,
  PRIMARY KEY(library_id, rel_dir)
);
CREATE TABLE IF NOT EXISTS notification(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER,
  public_id TEXT,
  title TEXT,
  lib TEXT,
  num TEXT,
  poster TEXT,
  created_at INTEGER DEFAULT 0,
  read INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS notify_log(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  item_id INTEGER,
  public_id TEXT,
  event TEXT,
  title TEXT,
  ok INTEGER DEFAULT 0,
  error TEXT,
  created_at INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS item_user(
  item_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  favorite INTEGER DEFAULT 0,
  played INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, user_key)
);
CREATE TABLE IF NOT EXISTS media_user(
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  favorite INTEGER DEFAULT 0,
  played INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_cat_media_user_file ON media_user(media_file_id, user_key);
CREATE TABLE IF NOT EXISTS media_probe(
  media_file_id INTEGER PRIMARY KEY,
  width INTEGER DEFAULT 0,
  height INTEGER DEFAULT 0,
  duration_ms INTEGER DEFAULT 0,
  bitrate INTEGER DEFAULT 0,
  video_codec TEXT DEFAULT '',
  audio_codec TEXT DEFAULT '',
  codec_tag TEXT DEFAULT '',
  container TEXT DEFAULT '',
  probed_mtime INTEGER DEFAULT 0,
  probed_at INTEGER DEFAULT 0,
  error TEXT DEFAULT ''
);
CREATE TABLE IF NOT EXISTS item_override(
  item_id INTEGER PRIMARY KEY,
  public_id TEXT DEFAULT '',
  kind TEXT DEFAULT '',
  tmdb_id INTEGER DEFAULT 0,
  title TEXT DEFAULT '',
  original TEXT DEFAULT '',
  overview TEXT DEFAULT '',
  year INTEGER DEFAULT 0,
  premiere_date INTEGER DEFAULT 0,
  studio TEXT DEFAULT '',
  runtime TEXT DEFAULT '',
  genres TEXT DEFAULT '',
  actors TEXT DEFAULT '',
  poster_file TEXT DEFAULT '',
  backdrop_file TEXT DEFAULT '',
  updated_at INTEGER DEFAULT 0
);
CREATE TABLE IF NOT EXISTS episode_override(
  media_file_id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL,
  public_id TEXT DEFAULT '',
  season_no INTEGER DEFAULT 0,
  episode_no INTEGER DEFAULT 0,
  title TEXT DEFAULT '',
  plot TEXT DEFAULT '',
  still_file TEXT DEFAULT '',
  updated_at INTEGER DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_ep_override_item ON episode_override(item_id);
CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT);
`

const SchemaFTS = `CREATE VIRTUAL TABLE IF NOT EXISTS item_fts USING fts5(title, num, tokenize='trigram');`

const FtsVersion = "2"

const DerivedVersion = "2"

var catSeriesSeasonSuffix = regexp.MustCompile(`(?i)\s*(?:第\s*[0-9一二三四五六七八九十百]+\s*季|season\s*\d+|s\d{1,3})\s*$`)

// SeriesKey normalizes a title into a stable key shared by all seasons
// of the same show. Season suffixes are stripped so "某剧 第二季" and "某剧"
// group together.
func SeriesKey(title, relDir string) string {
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

// SeriesTitle picks the show folder name for items inside a Season N
// directory so all seasons share the same series identity even when an NFO
// title is just "第 1 季".
func SeriesTitle(title, relDir string) string {
	p := filepath.ToSlash(strings.TrimSpace(relDir))
	base := filepath.Base(p)
	if base != "." && base != "/" && IsSeasonFolderName(base) {
		parent := filepath.Base(filepath.Dir(p))
		if parent != "." && parent != "/" && parent != "" {
			return parent
		}
	}
	return title
}

func SeriesKeyForItem(title, relDir string) string {
	return SeriesKey(SeriesTitle(title, relDir), relDir)
}

func TableHasColumn(db *sql.DB, table, col string) (bool, error) {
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

func AddColumn(db *sql.DB, table, col, decl string) error {
	ok, err := TableHasColumn(db, table, col)
	if err != nil || ok {
		return err
	}
	_, err = db.Exec(fmt.Sprintf("alter table %s add column %s %s", table, col, decl))
	return err
}

// EnsureV2Schema upgrades older catalog databases in place. It is
// idempotent and runs before the catalog becomes usable.
func EnsureV2Schema(db *sql.DB) error {
	if db == nil {
		return nil
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS episode_override(
  media_file_id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL,
  public_id TEXT DEFAULT '',
  season_no INTEGER DEFAULT 0,
  episode_no INTEGER DEFAULT 0,
  title TEXT DEFAULT '',
  plot TEXT DEFAULT '',
  still_file TEXT DEFAULT '',
  updated_at INTEGER DEFAULT 0
)`); err != nil {
		return err
	}
	cols := []struct{ table, col, decl string }{
		{"item", "deleted_at", "INTEGER DEFAULT 0"},
		{"item", "date_created", "INTEGER DEFAULT 0"},
		{"item", "series_key", "TEXT DEFAULT ''"},
		{"item", "season_no", "INTEGER DEFAULT 0"},
		{"item", "episode_no", "INTEGER DEFAULT 0"},
		{"media_file", "season_no", "INTEGER DEFAULT 0"},
		{"media_file", "episode_no", "INTEGER DEFAULT 0"},
		{"media_file", "strm_url", "TEXT DEFAULT ''"},
		{"media_file", "ep_title", "TEXT DEFAULT ''"},
		{"media_file", "ep_plot", "TEXT DEFAULT ''"},
		{"media_file", "ep_still", "TEXT DEFAULT ''"},
		{"episode_override", "still_file", "TEXT DEFAULT ''"},
	}
	for _, c := range cols {
		if err := AddColumn(db, c.table, c.col, c.decl); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.col, err)
		}
	}
	for _, q := range []string{
		"CREATE INDEX IF NOT EXISTS idx_cat_item_del_date ON item(deleted_at, date_created DESC, id DESC)",
		"CREATE INDEX IF NOT EXISTS idx_cat_item_series ON item(series_key, season_no)",
		"CREATE INDEX IF NOT EXISTS idx_cat_file_episode ON media_file(item_id, season_no, episode_no)",
		"CREATE INDEX IF NOT EXISTS idx_cat_file_strm_url ON media_file(strm_url)",
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	var ver string
	_ = db.QueryRow("select v from meta where k='catalog_derived_version'").Scan(&ver)
	if ver != DerivedVersion {
		if err := BackfillDerived(db); err != nil {
			return err
		}
	}
	return BackfillEpisodeMeta(db)
}

// BackfillDerived fills series_key/season_no/episode_no for databases
// created before those columns existed. It runs once and records a version.
func BackfillDerived(db *sql.DB) error {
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
		if se, ok := FolderSeason(filepath.ToSlash(r.relDir) + "/x"); ok {
			r.seasonNo = se
		}
		r.series = SeriesKeyForItem(r.title, r.relDir)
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
		if s, e, ok := EpisodeInfoLoose(r.relPath); ok {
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
	if _, err := tx.Exec("insert into meta(k,v) values('catalog_derived_version',?) on conflict(k) do update set v=excluded.v", DerivedVersion); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

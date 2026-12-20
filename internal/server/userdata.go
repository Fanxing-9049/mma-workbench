package server

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"mma/internal/store"
	"strings"
)

// User data (favorites, play progress, history) belongs to the user, not to
// the rebuildable media index. It lives in mma_state.db alongside accounts.
// The legacy catalog db still has these tables for rollback, but nothing
// writes to them anymore.
var userDataSchema = `
CREATE TABLE IF NOT EXISTS play_progress (
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  position_ms INTEGER DEFAULT 0,
  duration_ms INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_user_progress_time ON play_progress(user_key, updated_at DESC);
CREATE TABLE IF NOT EXISTS play_history (
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  position_ms INTEGER DEFAULT 0,
  last_event TEXT DEFAULT 'progress',
  play_count INTEGER DEFAULT 1,
  last_played_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_user_history_time ON play_history(user_key, last_played_at DESC);
CREATE TABLE IF NOT EXISTS item_user (
  item_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  favorite INTEGER DEFAULT 0,
  played INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, user_key)
);
CREATE TABLE IF NOT EXISTS media_user (
  item_id INTEGER NOT NULL,
  media_file_id INTEGER NOT NULL,
  user_key TEXT NOT NULL DEFAULT 'default',
  favorite INTEGER DEFAULT 0,
  played INTEGER DEFAULT 0,
  updated_at INTEGER DEFAULT 0,
  PRIMARY KEY(item_id, media_file_id, user_key)
);
CREATE INDEX IF NOT EXISTS idx_user_media_user_file ON media_user(media_file_id, user_key);
`

var userDataTables = []string{"play_progress", "play_history", "item_user", "media_user"}

// migrateLegacyUserData copies user-data rows from the legacy catalog db the
// first time the state db is used. It runs independently of migrateLegacyState
// because accounts may already have been migrated by an earlier build.
func (s *Server) migrateLegacyUserData(db *sql.DB) error {
	if db == nil {
		return nil
	}
	legacy := strings.TrimSpace(s.cfg.CatalogDB)
	if legacy == "" || legacy == s.stateDBPath() || !fileExists(legacy) {
		return nil
	}
	for _, t := range userDataTables {
		var n int
		if err := db.QueryRow(`select count(*) from ` + t).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil // already populated
		}
	}
	leg, err := sql.Open("sqlite", "file:"+legacy+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer leg.Close()
	var has int
	if err := leg.QueryRow(`select count(*) from sqlite_master where type='table' and name='play_progress'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		return nil
	}

	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `attach database ? as legacy`, "file:"+legacy+"?mode=ro"); err != nil {
		if _, err2 := conn.ExecContext(ctx, `attach database ? as legacy`, legacy); err2 != nil {
			return fmt.Errorf("attach legacy user data db: %w", err2)
		}
	}
	defer func() { _, _ = conn.ExecContext(ctx, `detach database legacy`) }()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	copied := 0
	for _, table := range userDataTables {
		cols, ok, err := store.SharedTableColumns(ctx, conn, table)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		list := strings.Join(cols, ",")
		q := fmt.Sprintf(`insert or ignore into main.%s(%s) select %s from legacy.%s`, table, list, list, table)
		res, err := tx.ExecContext(ctx, q)
		if err != nil {
			return fmt.Errorf("copy %s: %w", table, err)
		}
		if c, err := res.RowsAffected(); err == nil {
			copied += int(c)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[state] migrated %d user-data rows from legacy catalog db %s", copied, legacy)
	return nil
}

// userDB returns the state database that owns user data.
func (s *Server) userDB() *sql.DB {
	st := s.ensureAuthStore()
	if st == nil {
		return nil
	}
	return st.db
}

func (s *Server) userQueryMaps(q string, args ...any) []map[string]any {
	return queryMapsDB(s.userDB(), q, args...)
}

// catItemRowsByIDs loads live catalog item rows (with lib and host_path) for
// the given ids in chunks. Missing/deleted items are simply absent.
func (s *Server) catItemRowsByIDs(ids []int64) map[int64]map[string]any {
	out := map[int64]map[string]any{}
	if len(ids) == 0 {
		return out
	}
	c := s.catUsable()
	if c == nil || c.db == nil {
		return out
	}
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		ph := make([]string, len(part))
		args := make([]any, len(part))
		for i, id := range part {
			ph[i] = "?"
			args[i] = id
		}
		q := `select i.*, l.name as lib,
			(select count(*) from media_file mf2 where mf2.item_id=i.id and mf2.episode_no>0) as ec,
			(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1 and i.id in (` + strings.Join(ph, ",") + `)`
		for _, r := range c.queryMaps(q, args...) {
			out[mapInt64Must(r, "id")] = r
		}
	}
	return out
}

func libAllowed(allowed map[string]bool, name string) bool {
	if allowed == nil {
		return true
	}
	return allowed[name]
}

// deleteUserDataForFiles removes user rows attached to catalog media file ids
// that are being hard-deleted from the index.
func (s *Server) deleteUserDataForFiles(ids []int64) {
	db := s.userDB()
	if db == nil || len(ids) == 0 {
		return
	}
	s.userWriteMu.Lock()
	defer s.userWriteMu.Unlock()
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		ph := make([]string, len(part))
		args := make([]any, len(part))
		for i, id := range part {
			ph[i] = "?"
			args[i] = id
		}
		in := "(" + strings.Join(ph, ",") + ")"
		_, _ = db.Exec("delete from media_user where media_file_id in "+in, args...)
		_, _ = db.Exec("delete from play_progress where media_file_id in "+in, args...)
		_, _ = db.Exec("delete from play_history where media_file_id in "+in, args...)
	}
}

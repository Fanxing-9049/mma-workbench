// Package userdata owns the per-user tables (play progress, history,
// favorites/played flags) that live in mma_state.db.
package userdata

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"

	"mma/internal/store"
)

const Schema = `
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

var Tables = []string{"play_progress", "play_history", "item_user", "media_user"}

// MigrateLegacy copies user-data rows from the legacy catalog db the first
// time the state db is used. It is a no-op once any user-data table is
// non-empty or the legacy db has no play_progress table.
func MigrateLegacy(db *sql.DB, legacy string) error {
	if db == nil {
		return nil
	}
	legacy = strings.TrimSpace(legacy)
	if legacy == "" {
		return nil
	}
	for _, t := range Tables {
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
	for _, table := range Tables {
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

// DeleteForFiles removes user rows attached to media file ids that are being
// hard-deleted from the catalog index.
func DeleteForFiles(db *sql.DB, ids []int64) {
	if db == nil || len(ids) == 0 {
		return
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
		in := "(" + strings.Join(ph, ",") + ")"
		_, _ = db.Exec("delete from media_user where media_file_id in "+in, args...)
		_, _ = db.Exec("delete from play_progress where media_file_id in "+in, args...)
		_, _ = db.Exec("delete from play_history where media_file_id in "+in, args...)
	}
}

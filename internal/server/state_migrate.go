package server

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
)

// State tables live in mma_state.db. The legacy layout kept them inside the
// rebuildable catalog database (mma_catalog.db); migrateLegacyState copies them
// once into the new file and leaves the legacy rows untouched so an older
// binary can still be used to roll back.
var stateMigrateTables = []string{
	"role", "permission", "role_permission", "users", "library_access",
	"session_token", "audit_log", "webhook_delivery",
}

// migrateLegacyState copies durable state rows from the legacy catalog
// database into db when db is empty and the legacy file still has users.
func (s *Server) migrateLegacyState(db *sql.DB) error {
	if db == nil {
		return nil
	}
	legacy := strings.TrimSpace(s.cfg.CatalogDB)
	if legacy == "" || legacy == s.stateDBPath() || !fileExists(legacy) {
		return nil
	}
	var n int
	if err := db.QueryRow(`select count(*) from users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil // already populated
	}
	leg, err := sql.Open("sqlite", "file:"+legacy+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer leg.Close()
	var has int
	if err := leg.QueryRow(`select count(*) from sqlite_master where type='table' and name='users'`).Scan(&has); err != nil {
		return err
	}
	if has == 0 {
		return nil
	}
	var legacyUsers int
	if err := leg.QueryRow(`select count(*) from users`).Scan(&legacyUsers); err != nil || legacyUsers == 0 {
		return err
	}

	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `attach database ? as legacy`, "file:"+legacy+"?mode=ro"); err != nil {
		if _, err2 := conn.ExecContext(ctx, `attach database ? as legacy`, legacy); err2 != nil {
			return fmt.Errorf("attach legacy state db: %w", err2)
		}
	}
	defer func() { _, _ = conn.ExecContext(ctx, `detach database legacy`) }()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	copied := 0
	for _, table := range stateMigrateTables {
		cols, ok, err := sharedTableColumns(ctx, conn, table)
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
		if table == "users" {
			if c, err := res.RowsAffected(); err == nil {
				copied = int(c)
			}
		}
	}
	// Copy only the durable state keys from the shared meta table; catalog
	// meta keys (catalog_derived_version, ...) stay in the catalog db.
	var legacyMeta int
	if err := tx.QueryRowContext(ctx, `select count(*) from legacy.sqlite_master where type='table' and name='meta'`).Scan(&legacyMeta); err == nil && legacyMeta > 0 {
		_, _ = tx.ExecContext(ctx, `insert or ignore into main.meta(k,v) select k,v from legacy.meta where k in ('schema_version','owner_user_id')`)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	log.Printf("[state] migrated %d users from legacy catalog db %s", copied, legacy)
	return nil
}

// sharedTableColumns returns the columns present in both main.table and
// legacy.table, in main's column order.
func sharedTableColumns(ctx context.Context, conn *sql.Conn, table string) ([]string, bool, error) {
	mainCols, err := tableColumns(ctx, conn, "main", table)
	if err != nil || len(mainCols) == 0 {
		return nil, false, err
	}
	legacyCols, err := tableColumns(ctx, conn, "legacy", table)
	if err != nil || len(legacyCols) == 0 {
		return nil, false, err
	}
	set := map[string]bool{}
	for _, c := range legacyCols {
		set[c] = true
	}
	out := make([]string, 0, len(mainCols))
	for _, c := range mainCols {
		if set[c] {
			out = append(out, c)
		}
	}
	return out, len(out) > 0, nil
}

func tableColumns(ctx context.Context, conn *sql.Conn, schema, table string) ([]string, error) {
	rows, err := conn.QueryContext(ctx, fmt.Sprintf(`pragma %s.table_info(%s)`, schema, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

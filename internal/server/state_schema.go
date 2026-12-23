package server

import (
	"database/sql"
	"fmt"
)

// stateSchemaVersion is the schema version written to meta.schema_version.
// Bump it only together with an idempotent migration in stateColumnMigrations
// or an explicit step in migrateStateSchema.
const stateSchemaVersion = "1"

type stateColumnMigration struct {
	table  string
	column string
	decl   string
}

// stateColumnMigrations lists in-place column upgrades for state databases
// created by older builds. Every entry must be safe to re-run.
var stateColumnMigrations = []stateColumnMigration{
	{"webhook_delivery", "payload", "TEXT NOT NULL DEFAULT ''"},
}

// migrateStateSchema applies all idempotent state-db schema upgrades.
func migrateStateSchema(db *sql.DB) error {
	for _, m := range stateColumnMigrations {
		if err := addStateColumn(db, m.table, m.column, m.decl); err != nil {
			return fmt.Errorf("add %s.%s: %w", m.table, m.column, err)
		}
	}
	return nil
}

// addStateColumn adds a column to a state-db table if it is missing.
func addStateColumn(db *sql.DB, table, col, decl string) error {
	if db == nil {
		return nil
	}
	rows, err := db.Query(fmt.Sprintf("pragma table_info(%s)", table))
	if err != nil {
		return err
	}
	has := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == col {
			has = true
		}
	}
	rows.Close()
	if has {
		return nil
	}
	_, err = db.Exec(fmt.Sprintf("alter table %s add column %s %s", table, col, decl))
	return err
}

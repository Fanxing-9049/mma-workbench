package server

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateStateSchemaAddsMissingColumnAndIsIdempotent(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "state.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`create table webhook_delivery(id integer primary key)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateStateSchema(db); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	has, err := tableHasColumnForTest(db, "webhook_delivery", "payload")
	if err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Fatal("payload column was not added")
	}
}

func tableHasColumnForTest(db *sql.DB, table, col string) (bool, error) {
	rows, err := db.Query("pragma table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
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

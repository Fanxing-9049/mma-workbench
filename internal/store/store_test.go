package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestResolvePaths(t *testing.T) {
	if got := ResolveCatalogPath("/data", ""); got != "/data/mma_catalog.db" {
		t.Fatalf("catalog path = %q", got)
	}
	if got := ResolveCatalogPath("/data", "/x/c.db"); got != "/x/c.db" {
		t.Fatalf("explicit catalog path = %q", got)
	}
	if got := ResolveStatePath("/data", "", ""); got != "/data/mma_state.db" {
		t.Fatalf("state path = %q", got)
	}
	if got := ResolveStatePath("", "", "/x/c.db"); got != "/x/mma_state.db" {
		t.Fatalf("state beside catalog = %q", got)
	}
	if got := ResolveStatePath("", "/s/s.db", "/x/c.db"); got != "/s/s.db" {
		t.Fatalf("explicit state path = %q", got)
	}
}

func TestOpenRWAndRO(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "t.db")
	db, err := OpenRW(p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table t(x int); insert into t values(1)`); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenRO(p)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	var n int
	if err := ro.QueryRow(`select count(*) from t`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("ro count=%d err=%v", n, err)
	}
	if _, err := ro.Exec(`insert into t values(2)`); err == nil {
		t.Fatal("read-only pool accepted a write")
	}
}

func TestMigrateLegacyState(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "legacy.db")
	state := filepath.Join(dir, "state.db")
	ldb, err := OpenRW(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`create table users(id text primary key, username text);
		create table meta(k text primary key, v text);
		insert into users values('u1','admin');
		insert into meta values('schema_version','1'),('catalog_derived_version','7')`); err != nil {
		t.Fatal(err)
	}
	ldb.Close()
	sdb, err := OpenRW(state)
	if err != nil {
		t.Fatal(err)
	}
	defer sdb.Close()
	if _, err := sdb.Exec(`create table users(id text primary key, username text);
		create table meta(k text primary key, v text)`); err != nil {
		t.Fatal(err)
	}
	if err := MigrateLegacyState(sdb, legacy, state); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := sdb.QueryRow(`select count(*) from users`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("users=%d err=%v", n, err)
	}
	var derived string
	_ = sdb.QueryRow(`select v from meta where k='catalog_derived_version'`).Scan(&derived)
	if derived != "" {
		t.Fatalf("catalog meta leaked into state: %q", derived)
	}
	// second run must be a no-op
	if err := MigrateLegacyState(sdb, legacy, state); err != nil {
		t.Fatal(err)
	}
	_ = sql.ErrNoRows
}

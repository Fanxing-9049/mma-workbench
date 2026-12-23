package store

import (
	"bytes"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlowQueryWrapperDelegatesAndLogs(t *testing.T) {
	oldThreshold := SlowQueryThreshold
	SlowQueryThreshold = time.Nanosecond
	defer func() { SlowQueryThreshold = oldThreshold }()
	t.Setenv("MMA_SLOW_SQL_MS", "")

	var buf bytes.Buffer
	oldOut := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	}()

	db, err := OpenRW(filepath.Join(t.TempDir(), "slow.db"))
	if err != nil {
		t.Fatalf("OpenRW: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`create table t(id integer primary key, name text)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := db.Exec(`insert into t(name) values(?)`, "alpha"); err != nil {
		t.Fatalf("insert: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := tx.Exec(`insert into t(name) values(?)`, "beta"); err != nil {
		t.Fatalf("tx insert: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	var name string
	if err := db.QueryRow(`select name from t where id=?`, 1).Scan(&name); err != nil {
		t.Fatalf("select: %v", err)
	}
	if name != "alpha" {
		t.Fatalf("name = %q, want alpha", name)
	}
	var count int
	if err := db.QueryRow(`select count(*) from t`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
	if !strings.Contains(buf.String(), "[slow sql]") {
		t.Fatalf("expected slow sql log, got %q", buf.String())
	}
}

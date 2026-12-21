package userdata

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMigrateLegacyAndDeleteForFiles(t *testing.T) {
	dir := t.TempDir()
	legacy := openTestDB(t, dir+"/legacy.db")
	if _, err := legacy.Exec(`insert into play_progress(item_id,media_file_id,user_key,position_ms) values(1,10,'default',500);
		insert into media_user(item_id,media_file_id,user_key,favorite) values(1,10,'default',1)`); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dir+"/state.db")
	if err := MigrateLegacy(db, dir+"/legacy.db"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`select count(*) from play_progress where media_file_id=10`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("progress n=%d err=%v", n, err)
	}
	// Second run is a no-op because the table is populated.
	if err := MigrateLegacy(db, dir+"/legacy.db"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`select count(*) from play_progress`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("after rerun n=%d err=%v", n, err)
	}
	DeleteForFiles(db, []int64{10})
	if err := db.QueryRow(`select count(*) from play_progress`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after delete progress=%d err=%v", n, err)
	}
	if err := db.QueryRow(`select count(*) from media_user`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after delete media_user=%d err=%v", n, err)
	}
	// Nil db is a no-op.
	if err := MigrateLegacy(nil, dir+"/legacy.db"); err != nil {
		t.Fatal(err)
	}
	DeleteForFiles(nil, []int64{1})
}

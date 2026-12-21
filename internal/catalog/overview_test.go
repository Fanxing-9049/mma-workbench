package catalog

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestReaderOverview(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/o.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
		create table library(id integer primary key, name text, enabled integer);
		create table lib_stat(library_id integer primary key, total integer, no_poster integer, no_overview integer, updated_at integer);
		insert into library values(1,'电影',1),(2,'停用',0);
		insert into lib_stat values(1,10,2,3,0)`); err != nil {
		t.Fatal(err)
	}
	out := NewReader(db, nil).Overview()
	if MapInt64Must(out, "total") != 10 || MapInt64Must(out, "no_poster") != 2 || MapInt64Must(out, "no_overview") != 3 {
		t.Fatalf("overview = %#v", out)
	}
	libs, _ := out["libs"].([]map[string]any)
	if len(libs) != 1 || MapStr(libs[0], "name") != "电影" {
		t.Fatalf("libs = %#v", out["libs"])
	}
}

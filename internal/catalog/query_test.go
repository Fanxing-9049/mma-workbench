package catalog

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestHashIDStable(t *testing.T) {
	a := HashID("电影", "某片 (2020)")
	if len(a) != 40 || a != HashID("电影", "某片 (2020)") || a == HashID("电影", "另一片") {
		t.Fatalf("HashID unstable: %q", a)
	}
}

func TestQueryMapsAndMapHelpers(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/q.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table t(id integer, title text); insert into t values(7,'hello')`); err != nil {
		t.Fatal(err)
	}
	rows := QueryMaps(db, `select id, title from t where id=?`, 7)
	if len(rows) != 1 {
		t.Fatalf("rows = %#v", rows)
	}
	if MapInt64Must(rows[0], "id") != 7 || MapStr(rows[0], "title") != "hello" {
		t.Fatalf("row = %#v", rows[0])
	}
	if _, ok := MapInt64(rows[0], "missing"); ok {
		t.Fatal("missing key reported ok")
	}
}

func TestAppendAllowedLibFilter(t *testing.T) {
	w, a := AppendAllowedLibFilter([]string{"x"}, nil, "l.name", nil)
	if len(w) != 1 || len(a) != 0 {
		t.Fatalf("nil allowed changed clause: %v %v", w, a)
	}
	w, _ = AppendAllowedLibFilter([]string{"x"}, nil, "l.name", map[string]bool{})
	if len(w) != 2 || w[1] != "1=0" {
		t.Fatalf("empty allowed = %v", w)
	}
	w, a = AppendAllowedLibFilter([]string{"x"}, nil, "l.name", map[string]bool{"b": true, "a": true})
	if len(w) != 2 || w[1] != "l.name in (?,?)" || len(a) != 2 || a[0] != "a" || a[1] != "b" {
		t.Fatalf("allowed = %v %v", w, a)
	}
}

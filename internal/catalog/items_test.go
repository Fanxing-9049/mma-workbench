package catalog

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestReaderItemsCachesAndInvalidates(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/i.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
		create table library(id integer primary key, name text, enabled integer);
		create table item(id integer primary key, library_id integer, title text, num text, sort_title text,
			deleted_at integer default 0, has_poster integer default 0, has_overview integer default 0, public_id text);
		create table media_file(id integer primary key, item_id integer, host_path text, is_primary integer default 0, episode_no integer default 0);
		insert into library values(1,'电影',1);
		insert into item(id,library_id,title,num,sort_title,public_id) values(10,1,'测试片','1','测试片','pub10');
		insert into media_file(item_id,host_path,is_primary) values(10,'/media/测试片.mkv',1)`); err != nil {
		t.Fatal(err)
	}
	r := NewReader(db, func(row map[string]any) map[string]any {
		return map[string]any{"id": MapStr(row, "public_id"), "name": MapStr(row, "title")}
	})
	first := r.Items("", "all", "", 1, 24, nil)
	if MapInt64Must(first, "total") != 1 {
		t.Fatalf("first total = %v", first["total"])
	}
	if _, err := db.Exec(`insert into item(id,library_id,title,num,sort_title,public_id) values(11,1,'新片','2','新片','pub11')`); err != nil {
		t.Fatal(err)
	}
	cached := r.Items("", "all", "", 1, 24, nil)
	if MapInt64Must(cached, "total") != 1 {
		t.Fatalf("expected cached total 1, got %v", cached["total"])
	}
	r.Invalidate()
	fresh := r.Items("", "all", "", 1, 24, nil)
	if MapInt64Must(fresh, "total") != 2 {
		t.Fatalf("fresh total = %v", fresh["total"])
	}
}

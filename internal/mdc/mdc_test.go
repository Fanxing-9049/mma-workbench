package mdc

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestEligibleLibrary(t *testing.T) {
	if !EligibleLibrary("JAV", "/Media/R+18/JAV") || !EligibleLibrary("x", "D:\\大洋马") || !EligibleLibrary("黄果短剧", "/mnt/x") {
		t.Fatal("expected eligible")
	}
	if EligibleLibrary("电影", "/Media/Movies") {
		t.Fatal("movies should not be eligible")
	}
}

func TestRelFromTarget(t *testing.T) {
	if got := RelFromTarget("/x/R+18/JAV/ABC-123/sub/file.mkv"); got != "ABC-123/sub" {
		t.Fatalf("rel = %q", got)
	}
	if got := RelFromTarget("/待整理/刮削中/刮削目录/ABC-123/a.mp4"); got != "ABC-123" {
		t.Fatalf("rel = %q", got)
	}
	if RelFromTarget("/other/path") != "" {
		t.Fatal("unexpected rel")
	}
}

func TestBuildItemIndexAndApplyState(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table task(id integer primary key, status integer, stage integer, error_message text,
		target_path text, number text, normalized_number text);
		insert into task values(1,2,3,'','/x/R+18/JAV/ABC-123/a.mkv','ABC-123','abc-123');
		insert into task values(5,1,0,'err','/x/R+18/JAV/ABC-123/b.mkv','','ABC-123')`); err != nil {
		t.Fatal(err)
	}
	idx := BuildItemIndex(db)
	if len(idx.Rel) != 1 || idx.Rel["ABC-123"].ID != 5 {
		t.Fatalf("rel index = %#v", idx.Rel)
	}
	if idx.Num["ABC-123"].ID != 5 || idx.Num["ABC-123"].ErrMsg != "err" {
		t.Fatalf("num index = %#v", idx.Num)
	}
	out := map[string]any{}
	ApplyState(out, true, idx.Num["ABC-123"], true)
	if out["mdc_state"] != "linked" || out["mdc_id"] != int64(5) || out["mdc_status"] != 1 {
		t.Fatalf("state = %#v", out)
	}
	out = map[string]any{}
	ApplyState(out, false, ItemInfo{}, false)
	if out["mdc_state"] != "non_mdc" || out["mdc_lib"] != false {
		t.Fatalf("non_mdc = %#v", out)
	}
}

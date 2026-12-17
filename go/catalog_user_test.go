package main

import (
	"path/filepath"
	"testing"
)

func TestCatalogMediaUserEpisodeState(t *testing.T) {
	root := t.TempDir()
	db := openSplitTestDB(t)
	defer db.Close()
	oldDB, oldDataDir := catalogDB, DataDir
	catalogDB = db
	DataDir = t.TempDir()
	defer func() { catalogDB, DataDir = oldDB, oldDataDir }()

	lib := Library{Name: "剧集库", Source: "local", Path: root}
	if _, err := db.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at) values(?,?,?,?,1,0)`, lib.Name, "local", root, root); err != nil {
		t.Fatal(err)
	}
	var libID int64
	if err := db.QueryRow("select id from library where name=?", lib.Name).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	showDir := filepath.Join(root, "测试剧 (2026)")
	seasonDir := filepath.Join(showDir, "Season 1")
	writeTestFile(t, filepath.Join(showDir, "tvshow.nfo"), `<tvshow><title>测试剧</title><year>2026</year><plot>简介</plot></tvshow>`)
	writeTestFile(t, filepath.Join(showDir, "poster.jpg"), "x")
	for _, ep := range []string{"S01E01", "S01E02", "S01E03"} {
		writeTestFile(t, filepath.Join(seasonDir, ep+".strm"), "http://example/"+ep)
	}
	tx, _ := db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, seasonDir, true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var pub string
	if err := db.QueryRow("select public_id from item where library_id=? and deleted_at=0 limit 1", libID).Scan(&pub); err != nil {
		t.Fatal(err)
	}
	detail := catalogDetail(pub)
	if detail == nil || detail["episode_mode"] != true {
		t.Fatalf("expected episode detail, got %#v", detail)
	}
	vs := detail["versions"].([]map[string]any)
	if len(vs) != 3 {
		t.Fatalf("versions = %d", len(vs))
	}
	byLabel := map[string]map[string]any{}
	for _, v := range vs {
		byLabel[str(v["label"])] = v
		if v["played"] != false || v["favorite"] != false {
			t.Fatalf("unexpected initial state: %#v", v)
		}
	}
	v1, v2, v3 := byLabel["第1集"], byLabel["第2集"], byLabel["第3集"]
	f1, f2, f3 := intval(v1["file_id"]), intval(v2["file_id"]), intval(v3["file_id"])
	if f1 == 0 || f2 == 0 || f3 == 0 {
		t.Fatalf("missing file_id: %v %v %v", v1["file_id"], v2["file_id"], v3["file_id"])
	}

	// 单集已看：只影响该集，整部剧仍未看完
	if !catalogAction(pub, "played", f1) {
		t.Fatal("file played failed")
	}
	detail = catalogDetail(pub)
	vs = detail["versions"].([]map[string]any)
	if detail["played"] != false {
		t.Fatalf("series should not be fully played: %#v", detail["played"])
	}
	for _, v := range vs {
		want := intval(v["file_id"]) == f1
		if v["played"] != want {
			t.Fatalf("episode %s played=%v want %v", str(v["label"]), v["played"], want)
		}
	}

	// 单集收藏：只影响该集，整部剧收藏不变
	if !catalogAction(pub, "favorite", f2) {
		t.Fatal("file favorite failed")
	}
	detail = catalogDetail(pub)
	vs = detail["versions"].([]map[string]any)
	if detail["favorite"] != false {
		t.Fatalf("series favorite changed: %#v", detail["favorite"])
	}
	for _, v := range vs {
		want := intval(v["file_id"]) == f2
		if v["favorite"] != want {
			t.Fatalf("episode %s favorite=%v want %v", str(v["label"]), v["favorite"], want)
		}
	}

	// 单集进度：第2集 50%，其他集不受影响
	if !catalogProgressSave(pub, str(v2["file"]), 500*10000, 1000*10000, false) {
		t.Fatal("progress save failed")
	}
	detail = catalogDetail(pub)
	vs = detail["versions"].([]map[string]any)
	for _, v := range vs {
		fid := intval(v["file_id"])
		if fid == f2 {
			if intval(v["progress_pct"]) != 50 || intval(v["progress_ms"]) != 500 || v["played"] != false {
				t.Fatalf("v2 progress = %#v", v)
			}
		} else if intval(v["progress_pct"]) != 0 {
			t.Fatalf("v %s unexpected progress %v", str(v["label"]), v["progress_pct"])
		}
	}

	// 第1集已有进度，标记已看只清第1集进度，第2集进度保留
	if !catalogProgressSave(pub, str(v1["file"]), 300*10000, 1000*10000, false) {
		t.Fatal("v1 progress save failed")
	}
	if !catalogAction(pub, "played", f1) {
		t.Fatal("v1 played failed")
	}
	var c1, c2 int
	_ = db.QueryRow("select count(*) from play_progress where item_id=(select id from item where public_id=?) and media_file_id=?", pub, f1).Scan(&c1)
	_ = db.QueryRow("select count(*) from play_progress where item_id=(select id from item where public_id=?) and media_file_id=?", pub, f2).Scan(&c2)
	if c1 != 0 || c2 != 1 {
		t.Fatalf("progress rows after played f1: f1=%d f2=%d", c1, c2)
	}

	// 第2集播放完成 -> 已看且进度清除；第3集看完后整部剧 played=true
	if !catalogProgressSave(pub, str(v2["file"]), 1000*10000, 1000*10000, false) {
		t.Fatal("v2 finish failed")
	}
	if !catalogAction(pub, "played", f3) {
		t.Fatal("v3 played failed")
	}
	detail = catalogDetail(pub)
	if detail["played"] != true {
		t.Fatalf("series should be fully played: %#v", detail["played"])
	}
	for _, v := range detail["versions"].([]map[string]any) {
		if v["played"] != true {
			t.Fatalf("episode %s should be played", str(v["label"]))
		}
	}

	// 取消第1集已看 -> 整部剧回到未看完
	if !catalogAction(pub, "unplayed", f1) {
		t.Fatal("unplayed f1 failed")
	}
	detail = catalogDetail(pub)
	if detail["played"] != false {
		t.Fatalf("series should be unplayed after one episode unplayed: %#v", detail["played"])
	}

	// 整部剧标记已看/未看：同步全部单集
	if !catalogAction(pub, "played", 0) {
		t.Fatal("series played failed")
	}
	detail = catalogDetail(pub)
	if detail["played"] != true {
		t.Fatalf("series played failed: %#v", detail["played"])
	}
	for _, v := range detail["versions"].([]map[string]any) {
		if v["played"] != true {
			t.Fatalf("episode %s should be played after series played", str(v["label"]))
		}
	}
	if !catalogAction(pub, "unplayed", 0) {
		t.Fatal("series unplayed failed")
	}
	detail = catalogDetail(pub)
	if detail["played"] != false {
		t.Fatalf("series unplayed failed: %#v", detail["played"])
	}
	for _, v := range detail["versions"].([]map[string]any) {
		if v["played"] != false {
			t.Fatalf("episode %s should be unplayed after series unplayed", str(v["label"]))
		}
	}

	// 不属于该条目的 file_id 应被拒绝
	if catalogAction(pub, "played", 999999) {
		t.Fatal("foreign file_id should fail")
	}
}

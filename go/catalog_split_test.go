package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func openSplitTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "cat.db")+"?mode=rwc")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(catalogSchema); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCatalogSplitMultiNumbers(t *testing.T) {
	root := t.TempDir()
	db := openSplitTestDB(t)
	defer db.Close()
	lib := Library{Name: "测试库", Source: "local", Path: root}
	if _, err := db.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at) values(?,?,?,?,1,0)`, lib.Name, "local", root, root); err != nil {
		t.Fatal(err)
	}
	var libID int64
	if err := db.QueryRow("select id from library where name=?", lib.Name).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(root, "JNT", "118JNT")
	for _, n := range []string{"001", "002", "003", "009", "011"} {
		writeTestFile(t, filepath.Join(folder, "118JNT-"+n+".strm"), "http://example/"+n)
		writeTestFile(t, filepath.Join(folder, "118JNT-"+n+".nfo"), "<movie><num>118JNT-"+n+"</num><title>标题"+n+"</title></movie>")
	}
	writeTestFile(t, filepath.Join(folder, "118JNT-002-poster.jpg"), "x")
	writeTestFile(t, filepath.Join(folder, "poster.jpg"), "x")
	tx, _ := db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, folder, true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var cnt int
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	if cnt != 5 {
		t.Fatalf("expected 5 items, got %d", cnt)
	}
	var num string
	var files int
	if err := db.QueryRow(`select i.num,(select count(*) from media_file mf where mf.item_id=i.id) from item i where i.rel_dir=?`, "JNT/118JNT#118JNT-2").Scan(&num, &files); err != nil {
		t.Fatal(err)
	}
	if num != "118JNT-002" || files != 1 {
		t.Fatalf("unexpected item: num=%s files=%d", num, files)
	}
	// 重扫不重复
	tx, _ = db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, folder, true, false, false); err != nil {
		t.Fatal(err)
	}
	tx.Commit()
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	if cnt != 5 {
		t.Fatalf("rescan duplicated: %d", cnt)
	}
}

func TestCatalogSplitSameNumberVersions(t *testing.T) {
	root := t.TempDir()
	db := openSplitTestDB(t)
	defer db.Close()
	lib := Library{Name: "测试库", Source: "local", Path: root}
	db.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at) values(?,?,?,?,1,0)`, lib.Name, "local", root, root)
	var libID int64
	db.QueryRow("select id from library where name=?", lib.Name).Scan(&libID)
	folder := filepath.Join(root, "A", "AOZ", "301-400", "AOZ-325")
	writeTestFile(t, filepath.Join(folder, "005AOZ-325.strm"), "x")
	writeTestFile(t, filepath.Join(folder, "AOZ-325-4K.strm"), "x")
	writeTestFile(t, filepath.Join(folder, "AOZ-325.strm"), "x")
	writeTestFile(t, filepath.Join(folder, "AOZ-325.nfo"), "<movie><num>AOZ-325</num><title>AOZ 325</title></movie>")
	tx, _ := db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, folder, true, false, false); err != nil {
		t.Fatal(err)
	}
	tx.Commit()
	var cnt, files int
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	db.QueryRow("select count(*) from media_file where item_id in (select id from item where library_id=? and deleted_at=0)", libID).Scan(&files)
	if cnt != 1 || files != 3 {
		t.Fatalf("expected 1 item/3 files, got %d/%d", cnt, files)
	}
	var primary string
	db.QueryRow("select rel_path from media_file where is_primary=1").Scan(&primary)
	if primary != "AOZ-325.strm" {
		t.Fatalf("primary = %s", primary)
	}
}

func TestCatalogSeriesSeasonGrouped(t *testing.T) {
	root := t.TempDir()
	db := openSplitTestDB(t)
	defer db.Close()
	lib := Library{Name: "剧集库", Source: "local", Path: root}
	if _, err := db.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at) values(?,?,?,?,1,0)`, lib.Name, "local", root, root); err != nil {
		t.Fatal(err)
	}
	var libID int64
	if err := db.QueryRow("select id from library where name=?", lib.Name).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	showDir := filepath.Join(root, "测试剧 (2024)")
	seasonDir := filepath.Join(showDir, "Season 1")
	writeTestFile(t, filepath.Join(showDir, "tvshow.nfo"), `<tvshow><title>测试剧</title><year>2024</year><premiered>2024-01-02</premiered><plot>简介</plot></tvshow>`)
	writeTestFile(t, filepath.Join(showDir, "poster.jpg"), "x")
	for _, ep := range []string{"S01E01", "S01E02", "S01E03"} {
		writeTestFile(t, filepath.Join(seasonDir, ep+".strm"), "http://example/"+ep)
		writeTestFile(t, filepath.Join(seasonDir, ep+".nfo"), `<episodedetails><title>`+ep+` 标题</title></episodedetails>`)
	}
	tx, _ := db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, seasonDir, true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var cnt, files int
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	db.QueryRow("select count(*) from media_file where item_id in (select id from item where library_id=? and deleted_at=0)", libID).Scan(&files)
	if cnt != 1 || files != 3 {
		t.Fatalf("expected 1 series item with 3 episodes, got items=%d files=%d", cnt, files)
	}
	var title, rel string
	var hasPoster int
	if err := db.QueryRow("select title,rel_dir,has_poster from item where library_id=? and deleted_at=0", libID).Scan(&title, &rel, &hasPoster); err != nil {
		t.Fatal(err)
	}
	if title != "测试剧" || rel != "测试剧 (2024)/Season 1" || hasPoster != 1 {
		t.Fatalf("unexpected item: title=%q rel=%q has_poster=%d", title, rel, hasPoster)
	}
	// 重扫不重复
	tx, _ = db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, seasonDir, true, false, false); err != nil {
		t.Fatal(err)
	}
	tx.Commit()
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	db.QueryRow("select count(*) from media_file where item_id in (select id from item where library_id=? and deleted_at=0)", libID).Scan(&files)
	if cnt != 1 || files != 3 {
		t.Fatalf("rescan duplicated: items=%d files=%d", cnt, files)
	}
}

func TestCatalogBareNumberEpisodes(t *testing.T) {
	files := []map[string]any{
		{"rel_path": "Season 1/063 4K.strm"},
		{"rel_path": "Season 1/58.strm"},
		{"rel_path": "Season 1/斗罗大陆Ⅱ绝世唐门.2023.S01E136.strm"},
		{"rel_path": "Season 1/074.4K.strm"},
	}
	if !catalogSortEpisodeFiles(files) {
		t.Fatal("expected episode mode for mixed bare-number and SxxExx files")
	}
	got := []string{}
	for _, f := range files {
		got = append(got, catalogFileLabel(f, true))
	}
	want := []string{"第58集", "第63集", "第74集", "第136集"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("labels=%v want=%v", got, want)
		}
	}
	// 单文件电影不应被误判为剧集
	movie := []map[string]any{{"rel_path": "1917.2019.1080p.mkv"}}
	if catalogSortEpisodeFiles(movie) {
		t.Fatal("single movie must not be episode mode")
	}
	// 季目录优先于文件名里写错的季号；Specials 排在最后并单独标注
	files2 := []map[string]any{
		{"rel_path": "Season 1/斗罗大陆 S02E91.strm"},
		{"rel_path": "Season 1/斗罗大陆 S01E90.strm"},
		{"rel_path": "Specials/S00E01.strm"},
		{"rel_path": "Season 1/斗罗大陆 S01E92.strm"},
	}
	if !catalogSortEpisodeFiles(files2) {
		t.Fatal("expected episode mode")
	}
	got2 := []string{}
	for _, f := range files2 {
		got2 = append(got2, catalogFileLabel(f, true))
	}
	want2 := []string{"第90集", "第91集", "第92集", "特别篇1"}
	for i := range want2 {
		if got2[i] != want2[i] {
			t.Fatalf("labels=%v want=%v", got2, want2)
		}
	}
}

func TestCatalogShowRootGroupsSeasonsAndMigratesOldSplits(t *testing.T) {
	root := t.TempDir()
	db := openSplitTestDB(t)
	defer db.Close()
	lib := Library{Name: "剧集库", Source: "local", Path: root}
	if _, err := db.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at) values(?,?,?,?,1,0)`, lib.Name, "local", root, root); err != nil {
		t.Fatal(err)
	}
	var libID int64
	if err := db.QueryRow("select id from library where name=?", lib.Name).Scan(&libID); err != nil {
		t.Fatal(err)
	}
	showDir := filepath.Join(root, "测试剧 (2024)")
	writeTestFile(t, filepath.Join(showDir, "tvshow.nfo"), `<tvshow><title>测试剧</title><year>2024</year><premiered>2024-01-02</premiered><plot>简介</plot></tvshow>`)
	writeTestFile(t, filepath.Join(showDir, "poster.jpg"), "x")
	for _, rel := range []string{"Season 1/S01E01.strm", "Season 1/S01E02.strm", "Season 2/S02E01.strm"} {
		writeTestFile(t, filepath.Join(showDir, filepath.FromSlash(rel)), "http://example/"+rel)
	}
	// 模拟旧版拆分数据：同一剧集的 season 下每集一个 item，media_file 仍占用 host_path。
	oldRel := "测试剧 (2024)/Season 1#stem:S01E01"
	if _, err := db.Exec(`insert into item(public_id,library_id,rel_dir,title,deleted_at) values(?,?,?,?,0)`, "old-active", libID, oldRel, "旧标题"); err != nil {
		t.Fatal(err)
	}
	var oldID int64
	db.QueryRow("select id from item where public_id='old-active'").Scan(&oldID)
	if _, err := db.Exec(`insert into media_file(item_id,rel_path,host_path) values(?,?,?)`, oldID, "S01E01.strm", filepath.Join(showDir, "Season 1", "S01E01.strm")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into item(public_id,library_id,rel_dir,title,deleted_at) values(?,?,?,?,1)`, "old-deleted", libID, "测试剧 (2024)/Season 1#stem:S01E02", "旧标题2"); err != nil {
		t.Fatal(err)
	}
	var oldDelID int64
	db.QueryRow("select id from item where public_id='old-deleted'").Scan(&oldDelID)
	if _, err := db.Exec(`insert into media_file(item_id,rel_path,host_path) values(?,?,?)`, oldDelID, "S01E02.strm", filepath.Join(showDir, "Season 1", "S01E02.strm")); err != nil {
		t.Fatal(err)
	}
	tx, _ := db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, showDir, true, false, false); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var cnt, files int
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	db.QueryRow("select count(*) from media_file where item_id in (select id from item where library_id=? and deleted_at=0)", libID).Scan(&files)
	if cnt != 1 || files != 3 {
		t.Fatalf("expected 1 show item with 3 episodes, got items=%d files=%d", cnt, files)
	}
	var title, rel string
	var hasPoster int
	if err := db.QueryRow("select title,rel_dir,has_poster from item where library_id=? and deleted_at=0", libID).Scan(&title, &rel, &hasPoster); err != nil {
		t.Fatal(err)
	}
	if title != "测试剧" || rel != "测试剧 (2024)" || hasPoster != 1 {
		t.Fatalf("unexpected show item: title=%q rel=%q has_poster=%d", title, rel, hasPoster)
	}
	var oldDeleted int
	var oldFiles int
	db.QueryRow("select deleted_at from item where id=?", oldID).Scan(&oldDeleted)
	db.QueryRow("select count(*) from media_file where item_id in (?,?)", oldID, oldDelID).Scan(&oldFiles)
	if oldDeleted == 0 || oldFiles != 0 {
		t.Fatalf("old split rows not migrated: old_deleted=%d old_files=%d", oldDeleted, oldFiles)
	}
}

func TestCatalogSplitSingleFolderCD(t *testing.T) {
	root := t.TempDir()
	db := openSplitTestDB(t)
	defer db.Close()
	lib := Library{Name: "测试库", Source: "local", Path: root}
	db.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at) values(?,?,?,?,1,0)`, lib.Name, "local", root, root)
	var libID int64
	db.QueryRow("select id from library where name=?", lib.Name).Scan(&libID)
	folder := filepath.Join(root, "J", "JNT", "118JNT", "118JNT-006")
	writeTestFile(t, filepath.Join(folder, "118JNT-006-cd1.strm"), "x")
	writeTestFile(t, filepath.Join(folder, "118JNT-006-cd2.strm"), "x")
	writeTestFile(t, filepath.Join(folder, "118JNT-006.nfo"), "<movie><num>118JNT-006</num><title>CD</title></movie>")
	tx, _ := db.Begin()
	if _, err := catalogIndexFolderTx(tx, libID, lib, folder, true, false, false); err != nil {
		t.Fatal(err)
	}
	tx.Commit()
	var cnt, files int
	db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&cnt)
	db.QueryRow("select count(*) from media_file where item_id in (select id from item where library_id=? and deleted_at=0)", libID).Scan(&files)
	if cnt != 1 || files != 2 {
		t.Fatalf("expected 1/2, got %d/%d", cnt, files)
	}
}

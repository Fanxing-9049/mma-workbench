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

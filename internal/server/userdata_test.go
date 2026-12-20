package server

import "testing"

func TestUserDataWritesLandInStateDB(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	c := srv.ensureCatalog()
	var itemID int64
	var pub string
	if err := c.db.QueryRow(`select id, public_id from item where title='测试剧集A'`).Scan(&itemID, &pub); err != nil {
		t.Fatal(err)
	}
	var fileID int64
	if err := c.db.QueryRow(`select id from media_file where item_id=? order by id limit 1`, itemID).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	const u = "u_state"
	if !srv.catalogAction(pub, "favorite", 0, u) {
		t.Fatal("catalogAction favorite returned false")
	}
	if !srv.catalogProgressSave(pub, "", 5_000_000, 60_000_000, false, u) {
		t.Fatal("catalogProgressSave returned false")
	}
	udb := srv.userDB()
	if udb == nil {
		t.Fatal("userDB nil")
	}
	var fav, prog int
	_ = udb.QueryRow(`select count(*) from item_user where item_id=? and user_key=? and favorite=1`, itemID, u).Scan(&fav)
	_ = udb.QueryRow(`select count(*) from play_progress where item_id=? and user_key=? and position_ms>0`, itemID, u).Scan(&prog)
	if fav != 1 || prog != 1 {
		t.Fatalf("state db user rows fav=%d progress=%d", fav, prog)
	}
	// The catalog db's legacy tables must stay empty.
	var legacy int
	_ = c.db.QueryRow(`select (select count(*) from item_user)+(select count(*) from media_user)+(select count(*) from play_progress)+(select count(*) from play_history)`).Scan(&legacy)
	if legacy != 0 {
		t.Fatalf("legacy catalog user tables written: %d rows", legacy)
	}
	// Purging a removed media file drops its per-file user rows.
	srv.deleteUserDataForFiles([]int64{fileID})
	var left int
	_ = udb.QueryRow(`select count(*) from play_progress where media_file_id=?`, fileID).Scan(&left)
	if left != 0 {
		t.Fatalf("play_progress rows after purge = %d", left)
	}
}

func TestGapStateIsPerServer(t *testing.T) {
	a := New(Config{Host: "127.0.0.1", DataDir: t.TempDir(), AuthUser: "a", AuthPass: "pass-a"})
	b := New(Config{Host: "127.0.0.1", DataDir: t.TempDir(), AuthUser: "b", AuthPass: "pass-b"})
	t.Cleanup(a.Close)
	t.Cleanup(b.Close)
	a.gapCacheClear()
	a.gap.batchMu.Lock()
	a.gap.batchJobs = map[string]*gapBatchJob{"x": {ID: "x", Status: "done"}}
	a.gap.batchMu.Unlock()
	b.gap.batchMu.Lock()
	n := len(b.gap.batchJobs)
	b.gap.batchMu.Unlock()
	if n != 0 {
		t.Fatalf("server b sees server a batch jobs: %d", n)
	}
}

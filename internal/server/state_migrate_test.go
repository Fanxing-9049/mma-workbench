package server

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openStateTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestStateDBMigratesFromLegacyCatalogDB(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "mma_catalog.db")
	ldb, err := sql.Open("sqlite", "file:"+legacy+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(rbacSchema); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if _, err := ldb.Exec(`insert into role(id,name,description,is_admin,is_system,created_at) values('owner','owner','',1,1,?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values('u-owner','admin','Admin','$2a$12$abcdefghijklmnopqrstuuJ0mYc8b8fQhJqYbVq3Z4j0k1l2m3n4o5p6','owner',1,2,1,0,?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into library_access(user_id,library_public_id,can_view,can_play,created_at) values('u-owner','libpub1',1,1,?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into session_token(token_hash,user_id,kind,created_at,last_seen_at,expires_at) values('hash1','u-owner','web',?,?,?)`, now, now, now+3600); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into audit_log(user_id,action,target_type,target_id,detail,ip,user_agent,created_at) values('u-owner','login_ok','user','u-owner','','127.0.0.1','test',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into meta(k,v) values('schema_version','1'),('owner_user_id','u-owner'),('catalog_derived_version','7')`); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(userDataSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at) values(10,11,'default',5000,60000,?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into play_history(item_id,media_file_id,user_key,position_ms,last_event,play_count,last_played_at) values(10,11,'default',5000,'progress',2,?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into item_user(item_id,user_key,favorite,played,updated_at) values(10,'default',1,0,?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := ldb.Exec(`insert into media_user(item_id,media_file_id,user_key,favorite,played,updated_at) values(10,11,'default',1,0,?)`, now); err != nil {
		t.Fatal(err)
	}
	if err := ldb.Close(); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Host: "127.0.0.1", DataDir: dir, CatalogDB: legacy,
		AuthUser: "admin", AuthPass: "secret-pass",
	}
	srv := New(cfg)
	t.Cleanup(srv.Close)

	statePath := filepath.Join(dir, "mma_state.db")
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("state db not created: %v", err)
	}
	if statePath == legacy {
		t.Fatal("state db must not be the catalog db")
	}
	sdb := openStateTestDB(t, statePath)
	var users, libs, sessions, audits int
	_ = sdb.QueryRow(`select count(*) from users`).Scan(&users)
	_ = sdb.QueryRow(`select count(*) from library_access`).Scan(&libs)
	_ = sdb.QueryRow(`select count(*) from session_token`).Scan(&sessions)
	_ = sdb.QueryRow(`select count(*) from audit_log`).Scan(&audits)
	if users != 1 || libs != 1 || sessions != 1 || audits != 1 {
		t.Fatalf("migrated counts users=%d libs=%d sessions=%d audits=%d", users, libs, sessions, audits)
	}
	var owner, schemaVer string
	_ = sdb.QueryRow(`select v from meta where k='owner_user_id'`).Scan(&owner)
	_ = sdb.QueryRow(`select v from meta where k='schema_version'`).Scan(&schemaVer)
	if owner != "u-owner" || schemaVer != "1" {
		t.Fatalf("state meta owner=%q schema=%q", owner, schemaVer)
	}
	var catalogVer string
	_ = sdb.QueryRow(`select v from meta where k='catalog_derived_version'`).Scan(&catalogVer)
	if catalogVer != "" {
		t.Fatalf("catalog meta key leaked into state db: %q", catalogVer)
	}

	// User data moved to the state db and legacy "default" rows were
	// rewritten to the owner id.
	var progress, history, itemUser, mediaUser int
	_ = sdb.QueryRow(`select count(*) from play_progress where user_key='u-owner' and position_ms=5000`).Scan(&progress)
	_ = sdb.QueryRow(`select count(*) from play_history where user_key='u-owner' and play_count=2`).Scan(&history)
	_ = sdb.QueryRow(`select count(*) from item_user where user_key='u-owner' and favorite=1`).Scan(&itemUser)
	_ = sdb.QueryRow(`select count(*) from media_user where user_key='u-owner' and favorite=1`).Scan(&mediaUser)
	if progress != 1 || history != 1 || itemUser != 1 || mediaUser != 1 {
		t.Fatalf("migrated user data progress=%d history=%d item_user=%d media_user=%d", progress, history, itemUser, mediaUser)
	}
	var leftover int
	_ = sdb.QueryRow(`select count(*) from play_progress where user_key='default'`).Scan(&leftover)
	if leftover != 0 {
		t.Fatalf("legacy default key left in state db: %d", leftover)
	}

	// Legacy rows stay in place so an older binary can roll back.
	ldb2 := openStateTestDB(t, legacy)
	var legacyUsers int
	_ = ldb2.QueryRow(`select count(*) from users`).Scan(&legacyUsers)
	if legacyUsers != 1 {
		t.Fatalf("legacy users = %d, want 1", legacyUsers)
	}
	var legacyProgress int
	_ = ldb2.QueryRow(`select count(*) from play_progress where user_key='default'`).Scan(&legacyProgress)
	if legacyProgress != 1 {
		t.Fatalf("legacy play_progress = %d, want 1", legacyProgress)
	}

	// Re-opening must not duplicate or overwrite anything.
	srv2 := New(cfg)
	t.Cleanup(srv2.Close)
	_ = sdb.QueryRow(`select count(*) from users`).Scan(&users)
	if users != 1 {
		t.Fatalf("users after reopen = %d, want 1", users)
	}

	// Emby ServerId is derived from the catalog path, not the state path.
	sum := sha1.Sum([]byte("mma|" + legacy))
	if got, want := srv.embyCompatServerID(), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("emby server id = %s, want %s", got, want)
	}
}

func TestStateDBFreshIsSeparateFromCatalog(t *testing.T) {
	dir := t.TempDir()
	catalog := filepath.Join(dir, "mma_catalog.db")
	cfg := Config{Host: "127.0.0.1", DataDir: dir, CatalogDB: catalog, AuthUser: "admin", AuthPass: "pw-test-123"}
	srv := New(cfg)
	t.Cleanup(srv.Close)
	state := filepath.Join(dir, "mma_state.db")
	if _, err := os.Stat(state); err != nil {
		t.Fatalf("state db missing: %v", err)
	}
	if _, err := os.Stat(catalog); !os.IsNotExist(err) {
		t.Fatalf("catalog db should not be created just by New(): err=%v", err)
	}
	sdb := openStateTestDB(t, state)
	var n int
	_ = sdb.QueryRow(`select count(*) from users`).Scan(&n)
	if n != 1 {
		t.Fatalf("fresh state users = %d, want 1 owner", n)
	}
}

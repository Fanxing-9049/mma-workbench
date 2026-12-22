package emby

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"mma/internal/store"
)

func openTestDB(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	db, err := store.OpenRW(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return path
}

func TestCredsTokenAndUserToken(t *testing.T) {
	ps := openTestDB(t, "ps.db")
	db, _ := store.OpenRW(ps)
	_, _ = db.Exec(`create table settings(key text, value text)`)
	_, _ = db.Exec(`insert into settings values('emby_api_key','APIKEY')`)
	db.Close()

	auth := openTestDB(t, "auth.db")
	adb, _ := store.OpenRW(auth)
	_, _ = adb.Exec(`create table Tokens_2(UserId int, IsActive int, AccessToken text, DateLastActivityInt int)`)
	_, _ = adb.Exec(`insert into Tokens_2 values(1,1,'UTOK',5)`)
	adb.Close()

	c := NewCreds(CredsDeps{
		OpenRO: func(p string) (*sql.DB, error) { return store.OpenRW(p) },
		PsDB:   ps,
		AuthDB: auth,
	})
	if got := c.Token(); got != "APIKEY" {
		t.Fatalf("Token = %q", got)
	}
	if got := c.UserToken(); got != "UTOK" {
		t.Fatalf("UserToken = %q", got)
	}
	// Missing auth db falls back to the API key.
	c2 := NewCreds(CredsDeps{OpenRO: func(p string) (*sql.DB, error) { return store.OpenRW(p) }, PsDB: ps, AuthDB: filepath.Join(t.TempDir(), "none.db")})
	if got := c2.UserToken(); got != "APIKEY" {
		t.Fatalf("UserToken fallback = %q", got)
	}
}

func TestCredsNoEmbyAndAPI(t *testing.T) {
	off := NewCreds(CredsDeps{NoEmby: true, APIJSON: func(string, string, time.Duration) (int, any, error) {
		t.Fatal("API must not be called when NoEmby")
		return 0, nil, nil
	}})
	if off.Up() || off.ServerID() != "" {
		t.Fatal("NoEmby creds should report down and empty server id")
	}
	calls := 0
	c := NewCreds(CredsDeps{APIJSON: func(method, path string, timeout time.Duration) (int, any, error) {
		calls++
		switch path {
		case "/System/Info":
			return 200, map[string]any{"Id": "SID"}, nil
		case "/Users":
			return 200, []any{map[string]any{"Id": "UID"}}, nil
		}
		return 404, nil, nil
	}})
	if !c.Up() || !c.Up() {
		t.Fatal("Up should be true")
	}
	if c.ServerID() != "SID" || c.ServerID() != "SID" {
		t.Fatal("ServerID mismatch")
	}
	if c.UserID() != "UID" || c.UserID() != "UID" {
		t.Fatal("UserID mismatch")
	}
	if calls != 3 {
		t.Fatalf("API calls = %d, want 3 (cached)", calls)
	}
}

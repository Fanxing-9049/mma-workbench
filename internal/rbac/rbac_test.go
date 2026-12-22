package rbac

import (
	"path/filepath"
	"testing"

	"mma/internal/store"
)

func TestRBACLifecycle(t *testing.T) {
	db, err := store.OpenRW(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(Schema); err != nil {
		t.Fatal(err)
	}
	Seed(db)
	ownerID, err := EnsureOwner(db, "admin", "secret-pass-1")
	if err != nil || ownerID == "" {
		t.Fatalf("owner=%q err=%v", ownerID, err)
	}
	owner, err := UserByID(db, ownerID)
	if err != nil || !owner.IsOwner || !owner.Can(PermSystemSettings) {
		t.Fatalf("owner=%+v err=%v", owner, err)
	}
	ids := ListUserIDs(db)
	if len(ids) != 1 {
		t.Fatalf("ids=%v", ids)
	}
	uid := NewID()
	if err := CreateUser(db, uid, "alice", "Alice", "hash", RoleUser, true, 2, false, 100); err != nil {
		t.Fatal(err)
	}
	if err := UpdateUser(db, uid, "Alice2", RoleAdmin, true, 3, true, 101); err != nil {
		t.Fatal(err)
	}
	u, err := UserByID(db, uid)
	if err != nil || u.RoleID != RoleAdmin || u.MaxDevices != 3 || !u.MustChangePW || !u.Can(PermUserManage) {
		t.Fatalf("u=%+v err=%v", u, err)
	}
	if ResolveRoleID(db, "owner") != RoleOwner || ResolveRoleID(db, "") != RoleUser {
		t.Fatal("ResolveRoleID mismatch")
	}
	if !RoleExists(db, RoleAdmin) || RoleExists(db, "nope") {
		t.Fatal("RoleExists mismatch")
	}
	if err := SetLibraries(db, uid, []LibraryGrant{{PublicID: "lib1", CanView: true, CanPlay: true}, {PublicID: "lib2", CanView: true}}, 102); err != nil {
		t.Fatal(err)
	}
	acc := UserLibraries(db, uid)
	if len(acc) != 2 || !acc["lib1"][1] || acc["lib2"][1] {
		t.Fatalf("acc=%v", acc)
	}
	SetPassword(db, uid, "hash2", true, 103)
	u, _, _ = UserByUsername(db, "alice")
	if u == nil || !u.MustChangePW {
		t.Fatalf("after reset u=%+v", u)
	}
	DeleteUser(db, uid)
	if _, err := UserByID(db, uid); err == nil {
		t.Fatal("user not deleted")
	}
}

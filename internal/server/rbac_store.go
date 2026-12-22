package server

import (
	"database/sql"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"mma/internal/store"
	"strings"
	"time"
)

func (s *Server) ensureAuthStore() *authStore {
	s.authOnce.Do(func() {
		st := &authStore{}
		s.auth = st
		path := s.stateDBPath()
		st.path = path
		if path == "" {
			st.err = errors.New("no state database path")
			return
		}
		store.EnsureDir(path)
		db, err := store.OpenRW(path)
		if err != nil {
			st.err = err
			store.Warnf("[rbac] open state db failed: %v", err)
			return
		}
		if _, err := db.Exec(rbacSchema); err != nil {
			st.err = err
			_ = db.Close()
			store.Warnf("[rbac] schema failed: %v", err)
			return
		}
		if _, err := db.Exec(userDataSchema); err != nil {
			st.err = err
			_ = db.Close()
			store.Warnf("[rbac] user data schema failed: %v", err)
			return
		}
		if err := store.MigrateLegacyState(db, s.cfg.CatalogDB, s.stateDBPath()); err != nil {
			store.Warnf("[state] legacy migration failed: %v", err)
		}
		if err := s.migrateLegacyUserData(db); err != nil {
			store.Warnf("[state] legacy user-data migration failed: %v", err)
		}
		_ = addStateColumn(db, "webhook_delivery", "payload", "TEXT NOT NULL DEFAULT ''")
		st.db = db
		s.seedRBACLocked(st.db)
		_ = s.setMetaDefault(st.db, "schema_version", "1")
		ownerID, err := s.ensureOwnerLocked(st.db)
		if err != nil {
			store.Warnf("[rbac] bootstrap owner failed: %v", err)
		}
		if err := s.migrateDefaultUserData(st.db, ownerID); err != nil {
			store.Warnf("[state] migrate default user data: %v", err)
		}
	})
	return s.auth
}

func (s *Server) setMetaDefault(db *sql.DB, k, v string) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`insert into meta(k,v) values(?,?) on conflict(k) do nothing`, k, v)
	return err
}

func (s *Server) seedRBACLocked(db *sql.DB) {
	if db == nil {
		return
	}
	now := time.Now().Unix()
	for _, r := range []struct {
		id, name, desc string
		isAdmin        int
	}{
		{roleOwner, "系统所有者", "拥有全部权限，不可删除/禁用/降级", 1},
		{roleAdmin, "管理员", "管理用户、媒体库与元数据，不能修改系统设置和所有者", 1},
		{roleUser, "普通用户", "仅可浏览与播放被授权的媒体库", 0},
	} {
		_, _ = db.Exec(`insert into role(id,name,description,is_admin,is_system,created_at) values(?,?,?,?,1,?)
			on conflict(id) do update set name=excluded.name, description=excluded.description, is_admin=excluded.is_admin, is_system=1`,
			r.id, r.name, r.desc, r.isAdmin, now)
	}
	for _, p := range allPermissions {
		_, _ = db.Exec(`insert into permission(key,description) values(?,?) on conflict(key) do update set description=excluded.description`,
			p, permissionDescriptions[p])
	}
	for role, perms := range rolePermissions {
		for _, p := range perms {
			_, _ = db.Exec(`insert into role_permission(role_id,permission_key) values(?,?) on conflict do nothing`, role, p)
		}
	}
	// Owner must always have every permission.
	for _, p := range allPermissions {
		_, _ = db.Exec(`insert into role_permission(role_id,permission_key) values(?,?) on conflict do nothing`, roleOwner, p)
	}
}

func (s *Server) ensureOwnerLocked(db *sql.DB) (string, error) {
	if db == nil {
		return "", errors.New("state db unavailable")
	}
	var n int
	if err := db.QueryRow(`select count(*) from users`).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		var id string
		_ = db.QueryRow(`select id from users where is_owner=1 order by created_at,id limit 1`).Scan(&id)
		return id, nil
	}
	user := strings.TrimSpace(s.cfg.AuthUser)
	pass := s.cfg.AuthPass
	if user == "" || pass == "" {
		return "", nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcryptCost)
	if err != nil {
		return "", err
	}
	id := newOpaqueID()
	now := time.Now().Unix()
	_, err = db.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values(?,?,?,?,?,1,2,1,0,?,?)`, id, user, user, string(hash), roleOwner, now, now)
	if err != nil {
		return "", err
	}
	_, _ = db.Exec(`insert or replace into meta(k,v) values('owner_user_id',?)`, id)
	return id, nil
}

// ownerID returns the owner user id from the durable state db ("" if absent).
func (s *Server) ownerID() string {
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return ""
	}
	var id string
	_ = st.db.QueryRow(`select id from users where is_owner=1 limit 1`).Scan(&id)
	return id
}

// migrateDefaultUserData rewrites legacy user_key='default' rows in the
// state db's user-data tables to the owner id.
func (s *Server) migrateDefaultUserData(db *sql.DB, ownerID string) error {
	if db == nil || ownerID == "" {
		return nil
	}
	hasTable := func(name string) bool {
		var n int
		_ = db.QueryRow(`select count(*) from sqlite_master where type='table' and name=?`, name).Scan(&n)
		return n > 0
	}
	if hasTable("play_progress") {
		_, _ = db.Exec(`insert or ignore into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at)
			select item_id,media_file_id,?,position_ms,duration_ms,updated_at from play_progress where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from play_progress where user_key='default'`)
	}
	if hasTable("play_history") {
		_, _ = db.Exec(`insert or ignore into play_history(item_id,media_file_id,user_key,position_ms,last_event,play_count,last_played_at)
			select item_id,media_file_id,?,position_ms,last_event,play_count,last_played_at from play_history where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from play_history where user_key='default'`)
	}
	if hasTable("item_user") {
		_, _ = db.Exec(`insert or ignore into item_user(item_id,user_key,favorite,played,updated_at)
			select item_id,?,favorite,played,updated_at from item_user where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from item_user where user_key='default'`)
	}
	if hasTable("media_user") {
		_, _ = db.Exec(`insert or ignore into media_user(item_id,media_file_id,user_key,favorite,played,updated_at)
			select item_id,media_file_id,?,favorite,played,updated_at from media_user where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from media_user where user_key='default'`)
	}
	return nil
}

func (s *Server) ensureLibraryPublicIDs(db *sql.DB) error {
	if db == nil {
		return nil
	}
	var n int
	if err := db.QueryRow(`select count(*) from sqlite_master where type='table' and name='library'`).Scan(&n); err != nil || n == 0 {
		return nil
	}
	rows, err := db.Query(`pragma table_info(library)`)
	if err != nil {
		return err
	}
	has := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == "public_id" {
			has = true
		}
	}
	rows.Close()
	if !has {
		if _, err := db.Exec(`alter table library add column public_id text`); err != nil {
			return err
		}
	}
	missing, err := db.Query(`select id from library where public_id is null or public_id=''`)
	if err != nil {
		return err
	}
	var ids []int64
	for missing.Next() {
		var id int64
		if missing.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	missing.Close()
	for _, id := range ids {
		_, _ = db.Exec(`update library set public_id=? where id=? and (public_id is null or public_id='')`, newOpaqueID(), id)
	}
	_, _ = db.Exec(`create unique index if not exists idx_library_public_id on library(public_id)`)
	return nil
}

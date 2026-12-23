package server

import (
	"database/sql"
	"errors"
	"mma/internal/rbac"
	"mma/internal/store"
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
		if err := store.MigrateLegacyState(db, s.cfgSnap().CatalogDB, s.stateDBPath()); err != nil {
			store.Warnf("[state] legacy migration failed: %v", err)
		}
		if err := s.migrateLegacyUserData(db); err != nil {
			store.Warnf("[state] legacy user-data migration failed: %v", err)
		}
		if err := migrateStateSchema(db); err != nil {
			store.Warnf("[state] schema migration failed: %v", err)
		}
		st.db = db
		s.seedRBACLocked(st.db)
		_ = s.setMetaDefault(st.db, "schema_version", stateSchemaVersion)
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

func (s *Server) seedRBACLocked(db *sql.DB) { rbac.Seed(db) }

func (s *Server) ensureOwnerLocked(db *sql.DB) (string, error) {
	return rbac.EnsureOwner(db, s.cfgSnap().AuthUser, s.cfgSnap().AuthPass)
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

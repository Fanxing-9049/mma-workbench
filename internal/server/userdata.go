package server

import (
	"database/sql"
	"mma/internal/catalog"
	"mma/internal/store"
	"mma/internal/userdata"
	"strings"
)

// userDataSchema is kept as an alias for the schema owned by internal/userdata.
var userDataSchema = userdata.Schema

func (s *Server) migrateLegacyUserData(db *sql.DB) error {
	legacy := strings.TrimSpace(s.cfgSnap().CatalogDB)
	if legacy == "" || legacy == s.stateDBPath() || !store.FileExists(legacy) {
		return nil
	}
	return userdata.MigrateLegacy(db, legacy)
}

// userDB returns the state database that owns user data.
func (s *Server) userDB() *sql.DB {
	st := s.ensureAuthStore()
	if st == nil {
		return nil
	}
	return st.db
}

func (s *Server) userQueryMaps(q string, args ...any) []map[string]any {
	return queryMapsDB(s.userDB(), q, args...)
}

// catItemRowsByIDs loads live catalog item rows (with lib and host_path) for
// the given ids in chunks. Missing/deleted items are simply absent.
func (s *Server) catItemRowsByIDs(ids []int64) map[int64]map[string]any {
	c := s.catUsable()
	if c == nil || c.db == nil {
		return map[int64]map[string]any{}
	}
	return catalog.ItemRowsByIDs(c.db, ids)
}

// deleteUserDataForFiles removes user rows attached to catalog media file ids
// that are being hard-deleted from the index.
func (s *Server) deleteUserDataForFiles(ids []int64) {
	db := s.userDB()
	if db == nil || len(ids) == 0 {
		return
	}
	s.userWriteMu.Lock()
	defer s.userWriteMu.Unlock()
	userdata.DeleteForFiles(db, ids)
}

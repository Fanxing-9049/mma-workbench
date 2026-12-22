package server

import (
	"database/sql"
	"mma/internal/store"
	"mma/internal/userdata"
	"strings"
)

// userDataSchema is kept as an alias for the schema owned by internal/userdata.
var userDataSchema = userdata.Schema

func (s *Server) migrateLegacyUserData(db *sql.DB) error {
	legacy := strings.TrimSpace(s.cfg.CatalogDB)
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
	out := map[int64]map[string]any{}
	if len(ids) == 0 {
		return out
	}
	c := s.catUsable()
	if c == nil || c.db == nil {
		return out
	}
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		ph := make([]string, len(part))
		args := make([]any, len(part))
		for i, id := range part {
			ph[i] = "?"
			args[i] = id
		}
		q := `select i.*, l.name as lib,
			(select count(*) from media_file mf2 where mf2.item_id=i.id and mf2.episode_no>0) as ec,
			(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1 and i.id in (` + strings.Join(ph, ",") + `)`
		for _, r := range c.queryMaps(q, args...) {
			out[mapInt64Must(r, "id")] = r
		}
	}
	return out
}

func libAllowed(allowed map[string]bool, name string) bool {
	if allowed == nil {
		return true
	}
	return allowed[name]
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

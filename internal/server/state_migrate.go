package server

import (
	"database/sql"

	"mma/internal/store"
)

// migrateLegacyState copies durable state rows from the legacy catalog
// database into db when db is empty and the legacy file still has users.
// The logic lives in internal/store.MigrateLegacyState.
func (s *Server) migrateLegacyState(db *sql.DB) error {
	return store.MigrateLegacyState(db, s.cfg.CatalogDB, s.stateDBPath())
}

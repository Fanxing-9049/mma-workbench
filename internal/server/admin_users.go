package server

import (
	"database/sql"
	"mma/internal/admin"
	"mma/internal/catalog"
	"mma/internal/rbac"
	"net/http"
)

func (s *Server) adminHandler() *admin.Handler {
	if s.admin != nil {
		return s.admin
	}
	s.admin = admin.New(admin.Deps{
		StateDB: func() *sql.DB {
			st := s.ensureAuthStore()
			if st == nil {
				return nil
			}
			return st.db
		},
		CurrentUser: currentAuthUser,
		Audit: func(r *http.Request, actor *rbac.User, action, targetType, targetID, detail string) {
			s.audit(r, actor, action, targetType, targetID, detail)
		},
		CatalogLibraryName:           s.catalogLibraryNameByPublicID,
		CatalogLibraryRefs:           func(withItems bool) []catalog.LibRef { return s.catalogLibraryRefs(withItems) },
		CatalogLibraryPublicIDByName: s.catalogLibraryPublicIDByName,
	})
	return s.admin
}

// handleAdmin dispatches /api/admin/* to the admin package.
func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	s.adminHandler().ServeAdmin(w, r)
}

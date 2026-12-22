package server

import "mma/internal/catalog"

// catalogLibRef is the catalog-side library row used by RBAC/admin handlers.
// The library table lives in the rebuildable catalog database, while
// library_access lives in the durable state database; handlers join the two
// in Go instead of across databases.
type catalogLibRef = catalog.LibRef

// catalogLibraryRefs lists libraries from the catalog db. It returns nil when
// the catalog is disabled or unavailable.
func (s *Server) catalogLibraryRefs(withItems bool) []catalogLibRef {
	c := s.ensureCatalog()
	if c == nil || c.db == nil {
		return nil
	}
	return catalog.LibraryRefs(c.db, withItems)
}

// catalogLibraryNameByPublicID resolves a library public_id to its name.
func (s *Server) catalogLibraryNameByPublicID(pid string) string {
	if pid == "" {
		return ""
	}
	for _, r := range s.catalogLibraryRefs(false) {
		if r.PublicID == pid {
			return r.Name
		}
	}
	return ""
}

// catalogLibraryPublicIDByName resolves a library name to its public_id.
func (s *Server) catalogLibraryPublicIDByName(name string) string {
	if name == "" {
		return ""
	}
	for _, r := range s.catalogLibraryRefs(false) {
		if r.Name == name {
			return r.PublicID
		}
	}
	return ""
}

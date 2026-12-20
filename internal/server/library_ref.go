package server

// catalogLibRef is the catalog-side library row used by RBAC/admin handlers.
// The library table lives in the rebuildable catalog database, while
// library_access lives in the durable state database; handlers join the two
// in Go instead of across databases.
type catalogLibRef struct {
	ID       int64
	PublicID string
	Name     string
	Source   string
	RootPath string
	Enabled  bool
	Items    int64
}

// catalogLibraryRefs lists libraries from the catalog db. It returns nil when
// the catalog is disabled or unavailable.
func (s *Server) catalogLibraryRefs(withItems bool) []catalogLibRef {
	c := s.ensureCatalog()
	if c == nil || c.db == nil {
		return nil
	}
	q := `select l.id, coalesce(l.public_id,''), l.name, coalesce(l.source,''), coalesce(l.root_path,''), coalesce(l.enabled,1), 0 from library l order by l.id`
	if withItems {
		q = `select l.id, coalesce(l.public_id,''), l.name, coalesce(l.source,''), coalesce(l.root_path,''), coalesce(l.enabled,1),
			(select count(*) from item i where i.library_id=l.id and i.deleted_at=0) from library l order by l.id`
	}
	rows, err := c.db.Query(q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []catalogLibRef
	for rows.Next() {
		var r catalogLibRef
		var en int
		if rows.Scan(&r.ID, &r.PublicID, &r.Name, &r.Source, &r.RootPath, &en, &r.Items) == nil {
			r.Enabled = en != 0
			out = append(out, r)
		}
	}
	return out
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

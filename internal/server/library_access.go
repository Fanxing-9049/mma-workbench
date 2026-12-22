package server

import (
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
)

func (s *Server) allowedLibrariesForUser(u *AuthUser, play bool) map[string]bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return nil
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return map[string]bool{}
	}
	col := "can_view"
	if play {
		col = "can_play"
	}
	rows, err := st.db.Query(`select library_public_id from library_access where user_id=? and `+col+`=1`, u.ID)
	if err != nil {
		return map[string]bool{}
	}
	defer rows.Close()
	granted := map[string]bool{}
	for rows.Next() {
		var pid string
		if rows.Scan(&pid) == nil {
			granted[pid] = true
		}
	}
	out := map[string]bool{}
	for _, ref := range s.catalogLibraryRefs(false) {
		if ref.Enabled && granted[ref.PublicID] {
			out[ref.Name] = true
		}
	}
	return out
}

func (s *Server) allowedLibraries(r *http.Request) map[string]bool {
	return s.allowedLibrariesForUser(currentAuthUser(r), false)
}

func (s *Server) allowedPlayLibraries(r *http.Request) map[string]bool {
	return s.allowedLibrariesForUser(currentAuthUser(r), true)
}

func (s *Server) canViewLibrary(u *AuthUser, lib string) bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	if lib == "" {
		return false
	}
	allowed := s.allowedLibrariesForUser(u, false)
	if allowed == nil {
		return true
	}
	return allowed[lib]
}

func (s *Server) canPlayLibrary(u *AuthUser, lib string) bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	if lib == "" {
		return false
	}
	allowed := s.allowedLibrariesForUser(u, true)
	if allowed == nil {
		return true
	}
	return allowed[lib]
}

func (s *Server) accessibleLibraryNames(u *AuthUser) []string {
	if u == nil || u.IsAdmin || u.IsOwner {
		libs := s.getLibraries()
		out := make([]string, 0, len(libs))
		for _, l := range libs {
			out = append(out, l.Name)
		}
		return out
	}
	allowed := s.allowedLibrariesForUser(u, false)
	out := make([]string, 0, len(allowed))
	for name := range allowed {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (s *Server) filteredLibraries(r *http.Request) []Library {
	all := s.getLibraries()
	u := currentAuthUser(r)
	if u == nil || u.IsAdmin || u.IsOwner {
		return all
	}
	allowed := s.allowedLibrariesForUser(u, false)
	out := make([]Library, 0, len(all))
	for _, l := range all {
		if allowed[l.Name] {
			out = append(out, l)
		}
	}
	return out
}

// itemAccessAllowed checks catalog item library ACL. For non-catalog items it
// allows admin/owner only; Emby fallback is not exposed to normal users until
// the Emby compatibility layer maps its ACL.
func (s *Server) itemAccessAllowed(r *http.Request, pub string, play bool) bool {
	u := currentAuthUser(r)
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return false
	}
	lib := mapStr(it, "lib")
	if play {
		return s.canPlayLibrary(u, lib)
	}
	return s.canViewLibrary(u, lib)
}

func (s *Server) denyItemAccess(w http.ResponseWriter, r *http.Request, pub string, play bool) bool {
	if s.itemAccessAllowed(r, pub, play) {
		return false
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
	return true
}

func (s *Server) libraryOfHostPath(hp string) string {
	c := s.catUsable()
	if c == nil || hp == "" {
		return ""
	}
	rows := c.queryMaps(`select l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
		where mf.host_path=? limit 1`, hp)
	if len(rows) > 0 {
		return mapStr(rows[0], "lib")
	}
	return ""
}

func (s *Server) libraryOfStrmURL(u string) string {
	if u == "" {
		return ""
	}
	c := s.catUsable()
	if c == nil {
		return ""
	}
	// Indexed lookup on media_file.strm_url (idx_cat_file_strm_url). This runs on
	// every proxied Range request, so it must never rebuild a full-table map.
	rows := c.queryMaps(`select l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
		where mf.strm_url=? and l.enabled=1 and i.deleted_at=0 limit 1`, u)
	if len(rows) > 0 {
		return mapStr(rows[0], "lib")
	}
	return ""
}

// strmURLIndex maps every .strm URL in enabled libraries to its library name.
// URLs are stored in media_file.strm_url during catalog scans, so the index is
// built from SQL instead of reading thousands of .strm files from disk.
func (s *Server) strmURLIndex() map[string]string {
	now := time.Now()
	if m, ok := s.strmIdxC.Get(now); ok {
		return m
	}
	c := s.catUsable()
	if c == nil {
		return nil
	}
	rows := c.queryMaps(`select mf.strm_url as u, l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
		where l.enabled=1 and i.deleted_at=0 and coalesce(mf.strm_url,'')<>''`)
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		if v := mapStr(r, "u"); v != "" {
			if _, ok := m[v]; !ok {
				m[v] = mapStr(r, "lib")
			}
		}
	}
	if len(m) == 0 {
		// Legacy databases not yet backfilled: read the .strm files once and
		// persist the URLs in the background so later calls are SQL-only.
		legacy := c.queryMaps(`select mf.host_path, l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
			where l.enabled=1 and mf.host_path like '%.strm'`)
		for _, r := range legacy {
			if v := readStrm(mapStr(r, "host_path")); v != "" {
				if _, ok := m[v]; !ok {
					m[v] = mapStr(r, "lib")
				}
			}
		}
		go s.backfillStrmURLs()
	} else {
		var missing int
		_ = c.db.QueryRow(`select count(*) from media_file where kind='strm' and coalesce(strm_url,'')=''`).Scan(&missing)
		if missing > 0 {
			go s.backfillStrmURLs()
		}
	}
	s.strmIdxC.Set(m, now)
	return m
}

// backfillStrmURLs fills media_file.strm_url for rows created before the
// column existed. Runs at most once per process.
func (s *Server) backfillStrmURLs() {
	if !s.strmIdxC.BeginBackfill() {
		return
	}
	defer s.strmIdxC.EndBackfill()
	c := s.catUsable()
	if c == nil || c.db == nil {
		return
	}
	start := time.Now()
	rows := c.queryMaps(`select id, host_path from media_file where kind='strm' and coalesce(strm_url,'')=''`)
	if len(rows) == 0 {
		return
	}
	filled, failed := 0, 0
	const batchSize = 500
	for startIdx := 0; startIdx < len(rows); startIdx += batchSize {
		end := startIdx + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		tx, err := c.db.Begin()
		if err != nil {
			log.Printf("[catalog] strm backfill begin: %v", err)
			return
		}
		updates := 0
		for _, r := range rows[startIdx:end] {
			u := readStrm(mapStr(r, "host_path"))
			if u == "" {
				failed++
				continue
			}
			if _, e := tx.Exec(`update media_file set strm_url=? where id=?`, u, mapInt64Must(r, "id")); e != nil {
				failed++
				continue
			}
			updates++
			filled++
		}
		if updates == 0 {
			_ = tx.Rollback()
			continue
		}
		if e := tx.Commit(); e != nil {
			log.Printf("[catalog] strm backfill commit: %v", e)
			return
		}
	}
	s.strmIdxC.Invalidate()
	log.Printf("[catalog] strm backfill: %d filled, %d skipped in %s", filled, failed, time.Since(start).Round(time.Millisecond))
}

// folderStrmURLAllowed checks cached folder-library scan entries for a .strm
// file whose URL equals u. The URL set is cached so requests never read files.
func (s *Server) folderStrmURLAllowed(u string) bool {
	return s.folderStrmC.Allowed(u, func() map[string]bool {
		var paths []string
		s.scanC.ForEach(func(e *scanEntry) {
			for _, it := range e.items {
				if strings.HasSuffix(strings.ToLower(it.Path), ".strm") {
					paths = append(paths, it.Path)
				}
			}
		})
		set := make(map[string]bool, len(paths))
		for _, p := range paths {
			if v := readStrm(p); v != "" {
				set[v] = true
			}
		}
		return set
	})
}

func (s *Server) denyLibraryAccess(w http.ResponseWriter, r *http.Request, lib string, play bool) bool {
	u := currentAuthUser(r)
	if u == nil || u.IsAdmin || u.IsOwner {
		return false
	}
	ok := s.canViewLibrary(u, lib)
	if play {
		ok = s.canPlayLibrary(u, lib)
	}
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return true
	}
	return false
}

// appendAllowedLibFilter appends an ACL filter on library name to a query.
// nil means "all libraries" (owner/admin or auth disabled); an empty map means
// "no libraries".

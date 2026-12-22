package server

import (
	"mma/internal/store"
	"net/http"
	"path/filepath"
	"strconv"
)

func (s *Server) handleCatalogSubtitle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub := q.Get("id")
	file := q.Get("file")
	fidStr := q.Get("fid")
	if pub == "" || file == "" {
		writeErr(w, 400, "missing id or file")
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	var fid int64
	if fidStr != "" {
		fid, _ = strconv.ParseInt(fidStr, 10, 64)
	}
	rows := s.catQueryMaps("select s.rel_path, mf.host_path from subtitle s join media_file mf on mf.id=s.media_file_id where mf.item_id=(select id from item where public_id=?) and s.rel_path=? limit 1", pub, file)
	if len(rows) == 0 && fid > 0 {
		rows = s.catQueryMaps("select s.rel_path, mf.host_path from subtitle s join media_file mf on mf.id=s.media_file_id where s.media_file_id=? and s.rel_path=? and mf.item_id=(select id from item where public_id=?) limit 1", fid, file, pub)
	}
	if len(rows) == 0 {
		writeText(w, 404, "not found")
		return
	}
	hp := mapStr(rows[0], "host_path")
	subPath := filepath.Join(filepath.Dir(hp), file)
	vtt, err := subtitleToVTT(subPath)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(vtt)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(vtt)
	}
}

func (s *Server) handleCatalogPoster(w http.ResponseWriter, r *http.Request, pub, fidStr string) {
	var fid int64
	if fidStr != "" {
		fid, _ = strconv.ParseInt(fidStr, 10, 64)
	}
	p := ""
	if fid > 0 {
		p = s.catArtworkPathFile(pub, "poster", fid)
	}
	if p == "" {
		p = s.catArtworkPath(pub, "poster")
	}
	if p == "" || !store.FileExists(p) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, p)
}

func (s *Server) handleCatalogImage(w http.ResponseWriter, r *http.Request, pub, kind string) {
	if kind == "" {
		kind = "backdrop"
	}
	p := s.catArtworkPath(pub, kind)
	if p == "" || !store.FileExists(p) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, p)
}

func (s *Server) handleCatalogActor(w http.ResponseWriter, r *http.Request) {
	pub := r.URL.Query().Get("id")
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		writeErr(w, 404, "item not found")
		return
	}
	writeJSON(w, 200, map[string]any{"name": "", "actor": "", "url": "", "actors": jsonStrArr(mapStr(it, "actors"))})
}

// handleCatalogStream resolves a catalog/emby item to its playable URL and redirects.
func (s *Server) handleCatalogStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pub := q.Get("id")
	ver := q.Get("ver")
	if pub == "" {
		writeErr(w, 400, "bad id")
		return
	}
	if s.denyItemAccess(w, r, pub, true) {
		return
	}
	hp := s.catalogStreamHostFile(pub, ver)
	if hp == "" {
		writeErr(w, 404, "item not found")
		return
	}
	var loc string
	if q.Get("proxy") == "1" || !directUAOK(r.UserAgent()) {
		loc = s.srcForHostfile(hp)
	} else {
		loc = s.directSrcForHostfile(hp)
	}
	if loc == "" {
		writeErr(w, 404, "no source")
		return
	}
	http.Redirect(w, r, loc, http.StatusFound)
}

func (s *Server) catalogStreamHostFile(pub, ver string) string {
	hp := ""
	if s.catUsable() != nil {
		hp = s.catHostFile(pub, ver)
	}
	if hp == "" {
		row := s.itemRow(pub)
		if row != nil {
			hp = s.mediaHostFile(mapStr(row, "Path"))
			if ver != "" {
				cand := filepath.Join(filepath.Dir(hp), filepath.Base(ver))
				if store.FileExists(cand) {
					hp = cand
				}
			}
		}
	}
	return hp
}

package server

import (
	"mma/internal/folder"
	"mma/internal/store"
	"net/http"
	"path/filepath"
	"time"
)

func (s *Server) srcForHostfile(hp string) string { return s.folderService().SrcForHostfile(hp) }

func (s *Server) directSrcForHostfile(hp string) string {
	return s.folderService().DirectSrcForHostfile(hp)
}

// handleLibStream resolves a folder-library entry and redirects the browser to
// the direct .strm URL (or the legacy proxy endpoint when proxy=1).
func (s *Server) handleLibStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	libname, rel, verFile := q.Get("lib"), q.Get("rel"), q.Get("ver")
	if s.denyLibraryAccess(w, r, libname, true) {
		return
	}
	_, _, _, _, it, ok := s.folderLibLookup(libname, rel)
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	hp := it.Path
	if verFile != "" {
		cand := filepath.Join(it.Folder, pyBasename(verFile))
		if store.FileExists(cand) {
			hp = cand
		}
	}
	if hp == "" || !store.FileExists(hp) {
		writeErr(w, 404, "file not found")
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

// readStrm returns the first http(s) URL line in a .strm file.
func readStrm(hp string) string { return folder.ReadStrm(hp) }

// allowedMediaFile mirrors _allowed_media_file.
func (s *Server) allowedMediaFile(hp string) bool { return s.folderService().AllowedMediaFile(hp) }

func nowUnix() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

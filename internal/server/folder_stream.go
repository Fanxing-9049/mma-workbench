package server

import (
	"bufio"
	"mma/internal/store"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *Server) srcForHostfile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		if u := readStrm(hp); u != "" {
			return "/api/emby/media?u=" + store.PyQuote(u, "")
		}
		return ""
	}
	return "/api/local/stream?p=" + store.PyQuote(hp, "")
}

// directSrcForHostfile returns the raw upstream URL for .strm entries so the
// browser can fetch it directly (ps2115 / strm302 handles UA/proxy itself).
// Local files keep using the MMA stream endpoint.
func (s *Server) directSrcForHostfile(hp string) string {
	if strings.HasSuffix(strings.ToLower(hp), ".strm") {
		if u := readStrm(hp); u != "" {
			return u
		}
		return ""
	}
	return s.srcForHostfile(hp)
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
func readStrm(hp string) string {
	f, err := os.Open(hp)
	if err != nil {
		return ""
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			return line
		}
		if err != nil {
			return ""
		}
	}
}

// allowedMediaFile mirrors _allowed_media_file.
func (s *Server) allowedMediaFile(hp string) bool {
	rp := store.RealPath(hp)
	roots := make([]string, 0, 8)
	// Only trust roots that are actually configured. An empty EmbyMediaHost
	// resolves to the process working directory (and an empty resolved root
	// used to fall back to "/"), which would expose arbitrary local files.
	if v := strings.TrimSpace(s.cfg.EmbyMediaHost); v != "" {
		if r := store.RealPath(v); r != "" {
			roots = append(roots, r)
		}
	}
	for _, l := range s.getLibraries() {
		if l.Source != "emby" {
			if r := s.resolveHostPath(l.Path); r != "" {
				roots = append(roots, store.RealPath(r))
			}
		}
	}
	for _, r := range roots {
		r = strings.TrimRight(r, "/")
		if r == "" {
			continue
		}
		if store.IsWithin(r, rp) {
			return true
		}
	}
	return false
}

func nowUnix() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

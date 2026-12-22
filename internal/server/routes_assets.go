package server

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"mma/internal/store"
	"mma/internal/web"
)

func (s *Server) serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	b, err := web.Asset(name)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	ct := "application/octet-stream"
	switch filepath.Ext(name) {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".js":
		ct = "application/javascript; charset=utf-8"
	case ".webmanifest":
		ct = "application/manifest+json; charset=utf-8"
	case ".png":
		ct = "image/png"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		w.Write(b)
	}
}

func (s *Server) serveViewer(w http.ResponseWriter, r *http.Request) {
	if b, err := web.Dist("viewer/index.html"); err == nil {
		writeRaw(w, 200, "text/html; charset=utf-8", b)
		return
	}
	s.serveAsset(w, r, "mma.html")
}

func (s *Server) serveAdmin(w http.ResponseWriter, r *http.Request) {
	if b, err := web.Dist("admin/index.html"); err == nil {
		writeRaw(w, 200, "text/html; charset=utf-8", b)
		return
	}
	s.serveAsset(w, r, "admin.html")
}

func (s *Server) serveDist(w http.ResponseWriter, r *http.Request, app, rel string) {
	b, err := web.Dist(app + "/" + rel)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	ct := "application/octet-stream"
	switch filepath.Ext(rel) {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".js":
		ct = "application/javascript; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	case ".png":
		ct = "image/png"
	case ".jpg", ".jpeg":
		ct = "image/jpeg"
	case ".webp":
		ct = "image/webp"
	case ".woff2":
		ct = "font/woff2"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		w.Write(b)
	}
}

// embyPublicBase returns the Emby base URL to use in redirects.
// When MMA_EMBY_URL is a loopback address (default), the request Host is used
// so browsers on the LAN can reach Emby directly (preserving the original behaviour).

func (s *Server) embyPublicBase(r *http.Request) string {
	base := strings.TrimRight(s.cfg.EmbyURL, "/")
	pu, err := url.Parse(base)
	if err != nil || pu.Hostname() == "" {
		return base
	}
	h := pu.Hostname()
	if h == "127.0.0.1" || h == "localhost" || h == "::1" {
		reqHost := r.Host
		if i := strings.Index(reqHost, ":"); i >= 0 {
			reqHost = reqHost[:i]
		}
		if reqHost == "" {
			reqHost = "127.0.0.1"
		}
		port := pu.Port()
		if port == "" {
			port = "8096"
		}
		return "http://" + reqHost + ":" + port
	}
	return base
}

// ---- task queries ----

func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	aid, err := strconv.Atoi(q.Get("id"))
	if err != nil {
		writeErr(w, 400, "bad id")
		return
	}
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rows, err := queryMaps(db, "select avatar_path from actress_profile where id = ?", aid)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if len(rows) == 0 || mapStr(rows[0], "avatar_path") == "" {
		writeText(w, 404, "not found")
		return
	}
	name := pyBasename(mapStr(rows[0], "avatar_path"))
	hp := filepath.Join(s.cfg.ActorPhotos, name)
	if !store.FileExists(hp) {
		writeText(w, 404, "not found")
		return
	}
	s.serveFile(w, r, hp)
}

var imgExtAllow = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".avif": true,
}

// handleImg serves an image referenced by a container path (e.g. /img?p=/av1/.../poster.jpg).
// The mapped path is resolved and checked against the mapped root so ".." and symlinks
// cannot escape. Only image extensions are served, and catalog paths are gated by the
// owning library's ACL (other mapped paths need metadata.edit).

func (s *Server) handleImg(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	if p == "" || !imgExtAllow[strings.ToLower(filepath.Ext(p))] {
		writeText(w, 404, "not found")
		return
	}
	hp, root, ok := s.hostPathRoot(p)
	if !ok || hp == "" {
		writeText(w, 404, "not found")
		return
	}
	rp := store.RealPath(hp)
	rr := store.RealPath(strings.TrimRight(root, "/"))
	if !store.IsWithin(rr, rp) || !store.FileExists(rp) {
		writeText(w, 404, "not found")
		return
	}
	if u := currentAuthUser(r); u != nil && !u.IsAdmin && !u.IsOwner {
		if lib := s.libraryOfHostPath(rp); lib != "" {
			if !s.canViewLibrary(u, lib) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
				return
			}
		} else if !u.Can(permMetadataEdit) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
			return
		}
	}
	s.serveFile(w, r, rp)
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, hp string) {
	f, err := os.Open(hp)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeText(w, 404, "not found")
		return
	}
	ct := mime.TypeByExtension(filepath.Ext(hp))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Cache-Control", "max-age=3600")
	w.WriteHeader(200)
	if r.Method == http.MethodHead {
		return
	}
	io.CopyBuffer(w, f, make([]byte, 256*1024))
}

// handleLocalStream mirrors _local_stream: single-range file streaming.

func (s *Server) handleLocalStream(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("p")
	if p == "" {
		writeErr(w, 400, "bad path")
		return
	}
	hp := store.RealPath(p)
	if !s.allowedMediaFile(hp) || !store.FileExists(hp) {
		// same body/type as the Python handler's _send(404, '{"error":"not found"}', "text/plain")
		writeRaw(w, 404, "text/plain", []byte(`{"error":"not found"}`))
		return
	}
	if lib := s.libraryOfHostPath(hp); lib != "" {
		if s.denyLibraryAccess(w, r, lib, true) {
			return
		}
	} else if u := currentAuthUser(r); u != nil && !u.IsAdmin && !u.IsOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return
	}
	f, err := os.Open(hp)
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeText(w, 404, "not found")
		return
	}
	size := st.Size()
	ctype := mime.TypeByExtension(filepath.Ext(hp))
	if ctype == "" {
		ctype = "video/mp4"
	}
	start, end, code := int64(0), size-1, 200
	if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
		spec := strings.TrimSpace(strings.Split(rng[6:], ",")[0])
		a, b, _ := strings.Cut(spec, "-")
		valid := true
		if a == "" {
			n, err := strconv.ParseInt(b, 10, 64)
			if err != nil {
				valid = false
			} else {
				start = size - n
				if start < 0 {
					start = 0
				}
			}
		} else {
			v, err := strconv.ParseInt(a, 10, 64)
			if err != nil {
				valid = false
			} else {
				start = v
				if b != "" {
					if e, err := strconv.ParseInt(b, 10, 64); err == nil && e < size-1 {
						end = e
					}
				}
			}
		}
		if !valid {
			start, end = 0, size-1
		} else {
			if start > end || start >= size {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
				w.Header().Set("Content-Length", "0")
				w.WriteHeader(416)
				return
			}
			code = 206
		}
	}
	length := end - start + 1
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	if code == 206 {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return
	}
	buf := make([]byte, 256*1024)
	left := length
	for left > 0 {
		n := int64(len(buf))
		if n > left {
			n = left
		}
		read, err := f.Read(buf[:n])
		if read > 0 {
			if _, werr := w.Write(buf[:read]); werr != nil {
				return
			}
			left -= int64(read)
		}
		if err != nil {
			return
		}
	}
}

// ---- POST routes ----

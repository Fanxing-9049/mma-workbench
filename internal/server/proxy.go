package server

import (
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// cdnUA is the User-Agent bound to 115 CDN direct-link signatures.
const cdnUA = "curl/7.88.1"

type cdnEntry struct {
	loc string
	at  time.Time
}

// strm302Location asks a strm302 endpoint for a fresh CDN redirect Location.
// It never follows redirects and always speaks plain HTTP (like the Python version).
func (s *Server) strm302Location(rawURL string, timeout time.Duration) string {
	pu, err := url.Parse(rawURL)
	if err != nil || pu.Hostname() == "" {
		return ""
	}
	host := pu.Hostname()
	port := pu.Port()
	if port == "" {
		port = "80"
	}
	target := "http://" + net.JoinHostPort(host, port) + pu.RequestURI()
	hdr := map[string]string{"User-Agent": cdnUA, "Accept": "*/*"}
	status, rh, _, err := s.fetch("GET", target, nil, hdr, timeout, s.rawClient)
	if err != nil {
		return ""
	}
	switch status {
	case 301, 302, 303, 307, 308:
		return rh.Get("Location")
	}
	return ""
}

// strm302LocationCached caches CDN locations per pickcode for 90s (max 64 entries).
func (s *Server) strm302LocationCached(rawURL string, force bool, timeout time.Duration) string {
	key := rawURL
	if pu, err := url.Parse(rawURL); err == nil {
		if pc := pu.Query().Get("pickcode"); pc != "" {
			key = pc
		}
	}
	now := time.Now()
	if !force {
		s.cdnMu.Lock()
		if e, ok := s.cdnLoc[key]; ok && now.Sub(e.at) < 90*time.Second {
			loc := e.loc
			s.cdnMu.Unlock()
			return loc
		}
		s.cdnMu.Unlock()
	}
	loc := s.strm302Location(rawURL, timeout)
	if loc != "" {
		s.cdnMu.Lock()
		s.cdnLoc[key] = &cdnEntry{loc: loc, at: time.Now()}
		if len(s.cdnLoc) > 64 {
			type kv struct {
				k string
				t time.Time
			}
			all := make([]kv, 0, len(s.cdnLoc))
			for k, e := range s.cdnLoc {
				all = append(all, kv{k, e.at})
			}
			sort.Slice(all, func(i, j int) bool { return all[i].t.Before(all[j].t) })
			for i := 0; i < len(all) && i < 16; i++ {
				delete(s.cdnLoc, all[i].k)
			}
		}
		s.cdnMu.Unlock()
	}
	return loc
}

// cdnOpen opens a CDN URL with the curl UA and optional Range header.
func (s *Server) cdnOpen(rawURL, rng string) (*http.Response, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", cdnUA)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	return s.rawClient.Do(req)
}

// handleEmbyMedia proxies an upstream media URL (strm302 -> 115 CDN) with Range passthrough.
func (s *Server) handleEmbyMedia(w http.ResponseWriter, r *http.Request) {
	up := r.URL.Query().Get("u")
	pu, err := url.Parse(up)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
		writeJSON(w, 400, map[string]any{"error": "bad url"})
		return
	}
	if len(s.cfg.ProxyAllow) > 0 && !s.cfg.ProxyAllow[pu.Hostname()] {
		writeJSON(w, 400, map[string]any{"error": "host not allowed"})
		return
	}
	if u := currentAuthUser(r); u != nil && !u.IsAdmin && !u.IsOwner {
		lib := s.libraryOfStrmURL(up)
		if lib == "" || !s.canPlayLibrary(u, lib) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
			return
		}
	}
	rng := r.Header.Get("Range")
	var resp *http.Response
	if strings.Contains(pu.Path, "/api/strm302/") {
		loc := s.strm302LocationCached(up, false, 20*time.Second)
		target := loc
		if target == "" {
			target = up
		}
		resp, err = s.cdnOpen(target, rng)
		if err == nil && (resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404) && loc != "" {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			loc = s.strm302LocationCached(up, true, 20*time.Second)
			target = loc
			if target == "" {
				target = up
			}
			resp, err = s.cdnOpen(target, rng)
		}
	} else {
		resp, err = s.cdnOpen(up, rng)
	}
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	defer resp.Body.Close()
	ctype := resp.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	if ctype == "application/octet-stream" || ctype == "binary/octet-stream" {
		if g := mime.TypeByExtension(path.Ext(pu.Path)); g != "" {
			ctype = g
		} else {
			ctype = "video/mp4"
		}
	}
	w.Header().Set("Content-Type", ctype)
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	buf := make([]byte, 512*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
		}
		if rerr != nil {
			return
		}
	}
}

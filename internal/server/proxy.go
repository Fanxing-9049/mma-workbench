package server

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// cdnUA is the User-Agent bound to 115 CDN direct-link signatures.
const cdnUA = "curl/7.88.1"

// directUAOK reports whether the browser UA can fetch a strm302 URL directly.
// 115 CDN only accepts a small set of UAs on signed links; other browsers get
// an invalid-signature 403, so they are sent through the server proxy instead.
func directUAOK(ua string) bool {
	return strings.Contains(ua, "Chrome/130.") || strings.HasPrefix(ua, "curl/") || strings.HasPrefix(ua, "VLC/")
}

type cdnEntry struct {
	loc string
	at  time.Time
}

// strm302Location asks a strm302 endpoint for a fresh CDN redirect Location.
// It never follows redirects and always speaks plain HTTP (like the Python version).
func (s *Server) strm302Location(rawURL string, timeout time.Duration) string {
	return s.strm302LocationCtx(context.Background(), rawURL, timeout)
}

func (s *Server) strm302LocationCtx(ctx context.Context, rawURL string, timeout time.Duration) string {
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
	status, rh, _, err := s.fetchCtx(ctx, "GET", target, nil, hdr, timeout, s.rawClient)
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
	return s.strm302LocationCachedCtx(context.Background(), rawURL, force, timeout)
}

func (s *Server) strm302LocationCachedCtx(ctx context.Context, rawURL string, force bool, timeout time.Duration) string {
	key := rawURL
	if pu, err := url.Parse(rawURL); err == nil {
		if pc := pu.Query().Get("pickcode"); pc != "" {
			key = pc
		}
	}
	if !force {
		if loc, ok := s.cdnC.Get(key); ok {
			return loc
		}
	}
	loc := s.strm302LocationCtx(ctx, rawURL, timeout)
	if loc != "" {
		s.cdnC.Put(key, loc)
	}
	return loc
}

// cdnOpen opens a CDN URL with the curl UA and optional Range header.
func (s *Server) cdnOpen(rawURL, rng string) (*http.Response, error) {
	return s.cdnOpenCtx(context.Background(), rawURL, rng)
}

func (s *Server) cdnOpenCtx(ctx context.Context, rawURL, rng string) (*http.Response, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", cdnUA)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	cl := s.mediaClient
	if cl == nil {
		cl = s.rawClient
	}
	return cl.Do(req)
}

// mediaURLTrustKey marks requests created internally (embyStream) that already
// passed item ACL checks and must not be re-validated against the strm index.
type mediaURLTrustKey struct{}

// isPrivateMediaHost reports whether host is a loopback/private/link-local IP
// literal or localhost. Hostnames are not resolved here to keep proxying fast.
func isPrivateMediaHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		return true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// mediaTargetAllowed validates a resolved CDN target URL (after strm302).
func (s *Server) mediaTargetAllowed(target string) bool {
	tu, err := url.Parse(target)
	if err != nil || (tu.Scheme != "http" && tu.Scheme != "https") || tu.Hostname() == "" {
		return false
	}
	if s.cfg.ProxyAllow[tu.Hostname()] {
		return true
	}
	if !s.authEnabled() {
		return true
	}
	return !isPrivateMediaHost(tu.Hostname())
}

// handleEmbyMedia proxies an upstream media URL (strm302 -> 115 CDN) with Range passthrough.
func (s *Server) handleEmbyMedia(w http.ResponseWriter, r *http.Request) {
	up := r.URL.Query().Get("u")
	pu, err := url.Parse(up)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") {
		writeErr(w, 400, "bad url")
		return
	}
	if len(s.cfg.ProxyAllow) > 0 && !s.cfg.ProxyAllow[pu.Hostname()] {
		writeErr(w, 400, "host not allowed")
		return
	}
	trusted, _ := r.Context().Value(mediaURLTrustKey{}).(bool)
	inStrm := false
	// SSRF guard: with auth enabled, only URLs that exist in a .strm file of the
	// catalog (or a folder library scan), or explicitly allow-listed hosts, may
	// be proxied. Previously any admin-supplied URL was fetched as-is.
	if s.authEnabled() && !trusted && !s.cfg.ProxyAllow[pu.Hostname()] {
		if s.libraryOfStrmURL(up) != "" {
			inStrm = true
		} else if s.folderStrmURLAllowed(up) {
			inStrm = true
		} else {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
			return
		}
	}
	// Loopback/private targets are only proxied when they come from a real .strm
	// entry (LAN strm302 servers) or are explicitly allow-listed; internal
	// embyStream calls are trusted and bypass this.
	if !trusted && !s.cfg.ProxyAllow[pu.Hostname()] && !inStrm && isPrivateMediaHost(pu.Hostname()) && !s.allowLoopbackProxy {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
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
		loc := s.strm302LocationCachedCtx(r.Context(), up, false, 20*time.Second)
		if loc != "" && !s.mediaTargetAllowed(loc) {
			loc = ""
		}
		target := loc
		if target == "" {
			target = up
		}
		resp, err = s.cdnOpenCtx(r.Context(), target, rng)
		if err == nil && (resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404) && loc != "" {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			loc = s.strm302LocationCachedCtx(r.Context(), up, true, 20*time.Second)
			if loc != "" && !s.mediaTargetAllowed(loc) {
				loc = ""
			}
			target = loc
			if target == "" {
				target = up
			}
			resp, err = s.cdnOpenCtx(r.Context(), target, rng)
		}
	} else {
		resp, err = s.cdnOpenCtx(r.Context(), up, rng)
	}
	if err != nil {
		s.emit("error", "emby", "emby.upstream_error", "上游媒体请求失败: "+err.Error(), map[string]any{"host": pu.Hostname()})
		writeErr(w, 500, "upstream error")
		return
	}
	if resp.StatusCode >= 500 {
		s.emit("warn", "emby", "emby.upstream_error", fmt.Sprintf("上游媒体返回 %d", resp.StatusCode), map[string]any{"host": pu.Hostname(), "status": resp.StatusCode})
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
	// Private browser cache lets rewind/seek reuse already-fetched ranges without
	// re-querying the 115 CDN; media files are immutable for a given strm URL.
	w.Header().Set("Cache-Control", "private, max-age=300")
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

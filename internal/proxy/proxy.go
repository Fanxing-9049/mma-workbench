package proxy

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DirectUAOK reports whether the browser UA can fetch a strm302 URL directly.
// 115 CDN only accepts a small set of UAs on signed links; other browsers get
// an invalid-signature 403, so they are sent through the server proxy instead.
func DirectUAOK(ua string) bool {
	return strings.Contains(ua, "Chrome/130.") || strings.HasPrefix(ua, "curl/") || strings.HasPrefix(ua, "VLC/")
}

// Cache stores resolved CDN locations keyed by pickcode.
type Cache interface {
	Get(key string) (string, bool)
	Put(key, loc string)
}

// Deps wires the resolver to the server HTTP helpers.
type Deps struct {
	Fetch     func(ctx context.Context, target string, hdr map[string]string, timeout time.Duration) (int, http.Header, error)
	Cache     Cache
	UserAgent string
}

// Service resolves strm302 redirect locations for 115 CDN links.
type Service struct{ d Deps }

// New builds a proxy resolver.
func New(d Deps) *Service { return &Service{d: d} }

// Location asks a strm302 endpoint for a fresh CDN redirect Location.
// It never follows redirects and always speaks plain HTTP (like the Python version).
func (s *Service) LocationCtx(ctx context.Context, rawURL string, timeout time.Duration) string {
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
	hdr := map[string]string{"User-Agent": s.d.UserAgent, "Accept": "*/*"}
	status, rh, err := s.d.Fetch(ctx, target, hdr, timeout)
	if err != nil {
		return ""
	}
	switch status {
	case 301, 302, 303, 307, 308:
		return rh.Get("Location")
	}
	return ""
}

// LocationCachedCtx caches CDN locations per pickcode for 90s (max 64 entries).
func (s *Service) LocationCachedCtx(ctx context.Context, rawURL string, force bool, timeout time.Duration) string {
	key := rawURL
	if pu, err := url.Parse(rawURL); err == nil {
		if pc := pu.Query().Get("pickcode"); pc != "" {
			key = pc
		}
	}
	if !force && s.d.Cache != nil {
		if loc, ok := s.d.Cache.Get(key); ok {
			return loc
		}
	}
	loc := s.LocationCtx(ctx, rawURL, timeout)
	if loc != "" && s.d.Cache != nil {
		s.d.Cache.Put(key, loc)
	}
	return loc
}

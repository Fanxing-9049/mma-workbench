package emby

import (
	"path"
	"strings"
)

// CompatVersion is the Emby ServerVersion advertised on compat routes.
const CompatVersion = "4.8.11.0"

// NormalizePath strips /emby prefixes and reports whether the request is an
// Emby compatibility path (either /emby/... or a root-level Emby route).
func NormalizePath(raw string) (string, bool) {
	p := path.Clean("/" + strings.TrimLeft(raw, "/"))
	was := false
	for len(p) >= 5 && strings.EqualFold(p[:5], "/emby") && (len(p) == 5 || p[5] == '/') {
		was = true
		p = p[5:]
		if p == "" {
			p = "/"
		}
	}
	if !was {
		pl := strings.ToLower(p)
		switch {
		case pl == "/items", strings.HasPrefix(pl, "/items/"),
			strings.HasPrefix(pl, "/users/"), strings.HasPrefix(pl, "/system/"),
			strings.HasPrefix(pl, "/videos/"), strings.HasPrefix(pl, "/shows/"),
			strings.HasPrefix(pl, "/sessions/"), strings.HasPrefix(pl, "/web/"):
			was = true
		}
	}
	return p, was
}

// PublicPath reports whether an Emby compat path is reachable without auth.
func PublicPath(p string) bool {
	switch strings.ToLower(p) {
	case "/", "/system/ping", "/system/info/public", "/system/configuration/public", "/users/public", "/users/authenticatebyname",
		"/web/manifest.json", "/web/index.html", "/web/strings/en-us.json":
		return true
	}
	return false
}

// CORSOriginAllowed reports whether origin may read credentialed responses:
// only the native emby-local://app shell and same-origin pages (http/https on host).
func CORSOriginAllowed(origin, host string) bool {
	if origin == "" {
		return false
	}
	return origin == "emby-local://app" ||
		origin == "http://"+host || origin == "https://"+host
}

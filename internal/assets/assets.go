package assets

import (
	"mime"
	"path/filepath"
	"strconv"
	"strings"
)

// AssetContentType maps embedded web asset extensions to Content-Type.
func AssetContentType(name string) string {
	switch filepath.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".webmanifest":
		return "application/manifest+json; charset=utf-8"
	case ".png":
		return "image/png"
	}
	return "application/octet-stream"
}

// DistContentType maps built frontend asset extensions to Content-Type.
func DistContentType(rel string) string {
	switch filepath.Ext(rel) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "application/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".woff2":
		return "font/woff2"
	}
	return "application/octet-stream"
}

// FileContentType returns the MIME type for a host file, or fallback.
func FileContentType(hostPath, fallback string) string {
	if ct := mime.TypeByExtension(filepath.Ext(hostPath)); ct != "" {
		return ct
	}
	return fallback
}

// ParseRange interprets a single-range "bytes=" header against size.
// It returns start/end inclusive and status 200 (no/invalid range), 206 (partial)
// or 416 (unsatisfiable).
func ParseRange(header string, size int64) (start, end int64, code int) {
	start, end, code = 0, size-1, 200
	if !strings.HasPrefix(header, "bytes=") {
		return start, end, code
	}
	spec := strings.TrimSpace(strings.Split(header[6:], ",")[0])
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
		return start, end, 200
	}
	if start > end || start >= size {
		return start, end, 416
	}
	return start, end, 206
}

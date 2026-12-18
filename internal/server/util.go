package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// pyQuote mimics urllib.parse.quote(s, safe=safe): unreserved chars (A-Za-z0-9_.-~)
// plus the characters in safe are kept, every other UTF-8 byte becomes %XX.
func pyQuote(s, safe string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '-' || c == '~' || strings.IndexByte(safe, c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xF])
		}
	}
	return b.String()
}

func jsonBytes(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"error":"encode failed"}`)
	}
	return b
}

// cleanRel resolves symlinks when possible, otherwise falls back to an absolute clean path.
func realPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if rp, err := filepath.EvalSymlinks(p); err == nil {
		return rp
	}
	return filepath.Clean(p)
}

// isWithin reports whether target is root itself or lies under root.
func isWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// clampInt mirrors self._int(q, key, default, lo, hi) in the Python handler.
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func parseClampedInt(s string, def, lo, hi int) int {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		v = def
	}
	return clampInt(v, lo, hi)
}

// parseISOTime parses the timestamp strings stored in mdc_ng.db (e.g. 2026-12-15T12:00:00 or with spaces/fractions).
func parseISOTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func stripTags(s string) string {
	// same effect as Python re.sub(r"<[^>]+>", "", s)
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			} else {
				b.WriteByte('>')
			}
		default:
			if depth == 0 {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}

// cleanPlot mirrors:
//
//	plot = re.sub(r"<br\s*/?>", "\n", plot)
//	plot = re.sub(r"<[^>]+>", "", plot).strip()
func cleanPlot(plot string) string {
	plot = brRe.ReplaceAllString(plot, "\n")
	return strings.TrimSpace(stripTags(plot))
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var errNotFound = errors.New("not found")

func errStr(s string) error { return errors.New(s) }

func fmtInt(n int64) string { return strconv.FormatInt(n, 10) }

// pathCleanDisplay normalizes a slash-separated display path (container path).
func cleanSlashPath(p string) string {
	if p == "" {
		return "/"
	}
	c := path.Clean(p)
	if !strings.HasPrefix(c, "/") {
		c = "/" + c
	}
	return c
}

func joinSlash(a, b string) string {
	if a == "/" {
		return "/" + b
	}
	return strings.TrimRight(a, "/") + "/" + b
}

// slashDir / slashBase work on container-style "/a/b/c" paths with forward slashes
// regardless of the host OS separator (task paths, Emby "/Media/..." paths).
func slashDir(p string) string {
	if p == "" {
		return ""
	}
	return path.Dir(p)
}

func slashBase(p string) string {
	if p == "" {
		return ""
	}
	return path.Base(p)
}

func warnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[mma] "+format+"\n", args...)
}

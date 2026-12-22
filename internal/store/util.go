package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var brRe = regexp.MustCompile(`<br\s*/?>`)

// PyQuote mimics urllib.parse.quote(s, safe=safe): unreserved chars (A-Za-z0-9_.-~)
// plus the characters in safe are kept, every other UTF-8 byte becomes %XX.
func PyQuote(s, safe string) string {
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

func JSONBytes(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"error":"encode failed"}`)
	}
	return b
}

// cleanRel resolves symlinks when possible, otherwise falls back to an absolute clean path.
func RealPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if rp, err := filepath.EvalSymlinks(p); err == nil {
		return rp
	}
	return filepath.Clean(p)
}

// IsWithin reports whether target is root itself or lies under root.
func IsWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func DirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func FileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// ClampInt mirrors self._int(q, key, default, lo, hi) in the Python handler.
func ClampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func ParseClampedInt(s string, def, lo, hi int) int {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		v = def
	}
	return ClampInt(v, lo, hi)
}

// ParseISOTime parses the timestamp strings stored in mdc_ng.db (e.g. 2026-12-15T12:00:00 or with spaces/fractions).
func ParseISOTime(s string) (time.Time, bool) {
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

func StripTags(s string) string {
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

// CleanPlot mirrors:
//
//	plot = re.sub(r"<br\s*/?>", "\n", plot)
//	plot = re.sub(r"<[^>]+>", "", plot).strip()
func CleanPlot(plot string) string {
	plot = brRe.ReplaceAllString(plot, "\n")
	return strings.TrimSpace(StripTags(plot))
}

func ErrString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var ErrNotFound = errors.New("not found")

func ErrStr(s string) error { return errors.New(s) }

func FmtInt(n int64) string { return strconv.FormatInt(n, 10) }

// pathCleanDisplay normalizes a slash-separated display path (container path).
func CleanSlashPath(p string) string {
	if p == "" {
		return "/"
	}
	c := path.Clean(p)
	if !strings.HasPrefix(c, "/") {
		c = "/" + c
	}
	return c
}

func JoinSlash(a, b string) string {
	if a == "/" {
		return "/" + b
	}
	return strings.TrimRight(a, "/") + "/" + b
}

// SlashDir / SlashBase work on container-style "/a/b/c" paths with forward slashes
// regardless of the host OS separator (task paths, Emby "/Media/..." paths).
func SlashDir(p string) string {
	if p == "" {
		return ""
	}
	return path.Dir(p)
}

func SlashBase(p string) string {
	if p == "" {
		return ""
	}
	return path.Base(p)
}

func Warnf(format string, args ...any) {
	slog.Warn(fmt.Sprintf(format, args...))
}

// PyTruthy approximates Python truthiness for JSON-decoded values.
func PyTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

func AsMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func AsSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func PyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	}
	return ""
}

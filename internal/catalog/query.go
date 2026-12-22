package catalog

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// HashID returns the stable catalog item id for a library-relative directory.
func HashID(libName, relDir string) string {
	sum := sha1.Sum([]byte("cat|" + libName + "|" + relDir))
	return hex.EncodeToString(sum[:])
}

// QueryMaps runs q and returns each row as a column->value map ([]byte as string).
func QueryMaps(db *sql.DB, q string, args ...any) []map[string]any {
	if db == nil {
		return nil
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) != nil {
			continue
		}
		m := make(map[string]any, len(cols))
		for i, col := range cols {
			if b, ok := vals[i].([]byte); ok {
				m[col] = string(b)
			} else {
				m[col] = vals[i]
			}
		}
		out = append(out, m)
	}
	return out
}

// QueryMapsErr is QueryMaps but returns the query error instead of swallowing it.
func QueryMapsErr(db *sql.DB, q string, args ...any) ([]map[string]any, error) {
	if db == nil {
		return nil, sql.ErrConnDone
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			continue
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MapInt64 extracts an int64-ish column value from a row map.
func MapInt64(m map[string]any, k string) (int64, bool) {
	v, ok := m[k]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case int64:
		return t, true
	case float64:
		return int64(t), true
	case int:
		return int64(t), true
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// MapInt64Must is MapInt64 ignoring presence.
func MapInt64Must(m map[string]any, k string) int64 {
	v, _ := MapInt64(m, k)
	return v
}

// MapStr extracts a string-ish column value from a row map.
func MapStr(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		if t == math.Trunc(t) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	}
	return fmt.Sprint(v)
}

// AppendAllowedLibFilter appends an "col in (...)" clause for the allowed
// library names (nil = unrestricted, empty = deny all).
func AppendAllowedLibFilter(where []string, args []any, col string, allowed map[string]bool) ([]string, []any) {
	if allowed == nil {
		return where, args
	}
	if len(allowed) == 0 {
		return append(where, "1=0"), args
	}
	names := make([]string, 0, len(allowed))
	for n := range allowed {
		names = append(names, n)
	}
	sort.Strings(names)
	ph := make([]string, len(names))
	for i, n := range names {
		ph[i] = "?"
		args = append(args, n)
	}
	where = append(where, col+" in ("+strings.Join(ph, ",")+")")
	return where, args
}

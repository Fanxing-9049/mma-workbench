package main

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

func openRO(path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("empty db path")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	return db, nil
}

var (
	dbPoolMu sync.Mutex
	dbPool   = map[string]*sql.DB{}
)

func poolDB(path string) (*sql.DB, error) {
	dbPoolMu.Lock()
	defer dbPoolMu.Unlock()
	if d, ok := dbPool[path]; ok {
		return d, nil
	}
	d, err := openRO(path)
	if err != nil {
		return nil, err
	}
	dbPool[path] = d
	return d, nil
}

func queryMaps(path, query string, args ...any) ([]map[string]any, error) {
	db, err := poolDB(path)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				m[c] = string(b)
			} else {
				m[c] = vals[i]
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func queryOne(path, query string, args ...any) (map[string]any, error) {
	rows, err := queryMaps(path, query, args...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}

func mdcDB() (string, error) {
	if _, err := os.Stat(DBFile); err != nil {
		return "", err
	}
	return DBFile, nil
}

func embyDB() (string, error) {
	if _, err := os.Stat(EmbyDB); err != nil {
		return "", fmt.Errorf("未配置 Emby 数据库（library.db）：%s", EmbyDB)
	}
	return EmbyDB, nil
}

func embyDBOK() bool { return fileExists(EmbyDB) }

func parseISO(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999", "2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999", "2006-01-02 15:04:05", "2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

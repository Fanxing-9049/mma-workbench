package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

func firstAny(vals ...any) any {
	for _, v := range vals {
		if v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
				continue
			}
			return v
		}
	}
	return nil
}

func intVal(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	case json.Number:
		n, err := x.Int64()
		return int(n), err == nil
	case string:
		var n int
		if _, err := fmt.Sscanf(strings.TrimSpace(x), "%d", &n); err == nil {
			return n, true
		}
	}
	return 0, false
}

var _ = sync.Mutex{}

// addStateColumn adds a column to a state-db table if it is missing. Used for
// in-place upgrades of tables created before the column existed.
func addStateColumn(db *sql.DB, table, col, decl string) error {
	if db == nil {
		return nil
	}
	rows, err := db.Query(fmt.Sprintf("pragma table_info(%s)", table))
	if err != nil {
		return err
	}
	has := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == col {
			has = true
		}
	}
	rows.Close()
	if has {
		return nil
	}
	_, err = db.Exec(fmt.Sprintf("alter table %s add column %s %s", table, col, decl))
	return err
}

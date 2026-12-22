package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"mma/internal/store"
	"net/http"
	"strings"
	"sync"
)

func (s *Server) adminRoles(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method not allowed")
		return
	}
	rows, err := st.db.Query(`select id,name,description,is_admin,is_system from role order by case id when 'owner' then 0 when 'admin' then 1 else 2 end, id`)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, desc string
		var ia, is int
		if rows.Scan(&id, &name, &desc, &ia, &is) != nil {
			continue
		}
		perms := []string{}
		pr, err := st.db.Query(`select permission_key from role_permission where role_id=? order by permission_key`, id)
		if err == nil {
			for pr.Next() {
				var p string
				if pr.Scan(&p) == nil {
					perms = append(perms, p)
				}
			}
			pr.Close()
		}
		out = append(out, map[string]any{"id": id, "name": name, "description": desc, "is_admin": ia != 0, "is_system": is != 0, "permissions": perms})
	}
	writeJSON(w, 200, map[string]any{"ok": true, "roles": out, "permissions": allPermissions})
}

func (s *Server) adminRolePermissions(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, roleID string) {
	switch r.Method {
	case http.MethodGet:
		rows, err := st.db.Query(`select permission_key from role_permission where role_id=? order by permission_key`, roleID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		defer rows.Close()
		perms := []string{}
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				perms = append(perms, p)
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "role_id": roleID, "permissions": perms})
	case http.MethodPut, http.MethodPost:
		if !actor.IsOwner {
			writeErr(w, http.StatusForbidden, "only owner can change role permissions")
			return
		}
		if roleID == roleOwner {
			writeErr(w, 400, "owner permissions are fixed")
			return
		}
		var n int
		_ = st.db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&n)
		if n == 0 {
			writeErr(w, 404, "role not found")
			return
		}
		body, tooBig := readBody(r, 16384)
		if tooBig {
			writeErr(w, 413, "too large")
			return
		}
		req, ok := parseJSONBody(body)
		if !ok {
			writeErr(w, 400, "bad request")
			return
		}
		raw, _ := req["permissions"].([]any)
		valid := map[string]bool{}
		for _, p := range allPermissions {
			valid[p] = true
		}
		perms := map[string]bool{}
		for _, x := range raw {
			p := strings.TrimSpace(store.PyStr(x))
			if p == "" {
				continue
			}
			if !valid[p] {
				writeErr(w, 400, "unknown permission: "+p)
				return
			}
			perms[p] = true
		}
		if roleID == roleAdmin {
			delete(perms, permSystemSettings)
		}
		tx, err := st.db.Begin()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		defer tx.Rollback()
		_, _ = tx.Exec(`delete from role_permission where role_id=?`, roleID)
		for p := range perms {
			_, _ = tx.Exec(`insert into role_permission(role_id,permission_key) values(?,?)`, roleID, p)
		}
		if err := tx.Commit(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		s.audit(r, actor, "role_permissions_update", "role", roleID, fmt.Sprintf("%d permissions", len(perms)))
		writeJSON(w, 200, map[string]any{"ok": true, "role_id": roleID, "permissions": perms})
	default:
		writeErr(w, 405, "method not allowed")
	}
}

func (s *Server) adminLibraries(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method not allowed")
		return
	}
	_ = st
	out := []map[string]any{}
	for _, ref := range s.catalogLibraryRefs(true) {
		out = append(out, map[string]any{"public_id": ref.PublicID, "name": ref.Name, "source": ref.Source, "root_path": ref.RootPath, "enabled": ref.Enabled, "items": ref.Items})
	}
	writeJSON(w, 200, map[string]any{"ok": true, "libraries": out})
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method not allowed")
		return
	}
	limit := parseLimit(r.URL.Query().Get("limit"), 100)
	if limit < 1 {
		limit = 1
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := st.db.Query(`select a.id,a.user_id,coalesce(u.username,''),a.action,a.target_type,a.target_id,a.detail,a.ip,a.user_agent,a.created_at
		from audit_log a left join users u on u.id=a.user_id order by a.id desc limit ?`, limit)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": true, "logs": []any{}})
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, created int64
		var uid, uname, action, tt, tid, detail, ip, ua string
		if rows.Scan(&id, &uid, &uname, &action, &tt, &tid, &detail, &ip, &ua, &created) == nil {
			out = append(out, map[string]any{
				"id": id, "user_id": uid, "username": uname, "action": action,
				"target_type": tt, "target_id": tid, "detail": detail,
				"ip": ip, "user_agent": ua, "created_at": created,
			})
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "logs": out})
}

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

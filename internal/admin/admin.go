package admin

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"io"
	"mma/internal/catalog"
	"mma/internal/rbac"
	"mma/internal/store"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Deps wires the admin HTTP handlers to server state.
type Deps struct {
	StateDB                      func() *sql.DB
	CurrentUser                  func(r *http.Request) *rbac.User
	Audit                        func(r *http.Request, actor *rbac.User, action, targetType, targetID, detail string)
	CatalogLibraryName           func(publicID string) string
	CatalogLibraryRefs           func(withItems bool) []catalog.LibRef
	CatalogLibraryPublicIDByName func(name string) string
}

// Handler serves /api/admin/*.
type Handler struct{ deps Deps }

// New builds a Handler.
func New(d Deps) *Handler { return &Handler{deps: d} }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"ok": false, "error": msg})
}

func readBody(r *http.Request, max int) ([]byte, bool) {
	if r.Body == nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, int64(max)+1))
	if err != nil {
		return nil, false
	}
	if len(b) > max {
		return b, true
	}
	return b, false
}

func parseJSONBody(b []byte) (map[string]any, bool) {
	var d map[string]any
	if len(b) == 0 {
		return map[string]any{}, true
	}
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return nil, false
	}
	return d, true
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

func parseLimit(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// ServeAdmin dispatches /api/admin/* requests.
func (h *Handler) ServeAdmin(w http.ResponseWriter, r *http.Request) {
	u := h.deps.CurrentUser(r)
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	db := h.deps.StateDB()
	if db == nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "state db unavailable"})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/"), "/")
	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 1 && parts[0] == "users":
		h.adminUsers(w, r, db, u, "")
	case len(parts) == 2 && parts[0] == "users":
		h.adminUsers(w, r, db, u, parts[1])
	case len(parts) == 3 && parts[0] == "users" && parts[2] == "reset-pw":
		h.adminUserResetPW(w, r, db, u, parts[1])
	case len(parts) == 3 && parts[0] == "users" && parts[2] == "libraries":
		h.adminUserLibraries(w, r, db, u, parts[1])
	case len(parts) == 1 && parts[0] == "roles":
		h.adminRoles(w, r, db, u)
	case len(parts) == 3 && parts[0] == "roles" && parts[2] == "permissions":
		h.adminRolePermissions(w, r, db, u, parts[1])
	case len(parts) == 1 && parts[0] == "libraries":
		h.adminLibraries(w, r, db, u)
	case len(parts) == 1 && parts[0] == "audit":
		h.adminAudit(w, r, db, u)
	default:
		writeErr(w, 404, "not found")
	}
}

func (h *Handler) adminUserMap(db *sql.DB, u *rbac.User) map[string]any {
	out := map[string]any{
		"id": u.ID, "username": u.Username, "display_name": u.DisplayName,
		"role_id": u.RoleID, "role_name": u.RoleName, "is_owner": u.IsOwner,
		"is_admin": u.IsAdmin, "enabled": u.Enabled, "max_devices": u.MaxDevices,
	}
	if db != nil {
		var created, updated, lastLogin, must int
		_ = db.QueryRow(`select created_at,updated_at,last_login_at,must_change_pw from users where id=?`, u.ID).Scan(&created, &updated, &lastLogin, &must)
		out["created_at"] = created
		out["updated_at"] = updated
		out["last_login_at"] = lastLogin
		out["must_change_pw"] = must != 0
		libs := []map[string]any{}
		for pid, flags := range rbac.UserLibraries(db, u.ID) {
			libs = append(libs, map[string]any{"library_public_id": pid, "name": h.deps.CatalogLibraryName(pid), "can_view": flags[0], "can_play": flags[1]})
		}
		out["libraries"] = libs
	}
	return out
}

func (h *Handler) adminUsers(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User, id string) {
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			ids := rbac.ListUserIDs(db)
			out := []map[string]any{}
			for _, x := range ids {
				if u, err := rbac.UserByID(db, x); err == nil {
					out = append(out, h.adminUserMap(db, u))
				}
			}
			writeJSON(w, 200, map[string]any{"ok": true, "users": out})
			return
		case http.MethodPost:
			h.adminCreateUser(w, r, db, actor)
			return
		default:
			writeErr(w, 405, "method not allowed")
			return
		}
	}
	target, err := rbac.UserByID(db, id)
	if err != nil || target == nil {
		writeErr(w, 404, "user not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"ok": true, "user": h.adminUserMap(db, target)})
	case http.MethodPatch, http.MethodPost:
		h.adminUpdateUser(w, r, db, actor, target)
	case http.MethodDelete:
		h.adminDeleteUser(w, r, db, actor, target)
	default:
		writeErr(w, 405, "method not allowed")
	}
}

func (h *Handler) adminCreateUser(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User) {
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
	username := strings.TrimSpace(store.PyStr(req["username"]))
	pw := store.PyStr(req["password"])
	if username == "" || pw == "" {
		writeErr(w, 400, "username and password required")
		return
	}
	roleID := rbac.ResolveRoleID(db, firstAny(req["role_id"], req["role"]))
	if roleID == rbac.RoleOwner {
		writeErr(w, 400, "cannot create another owner")
		return
	}
	if !actor.IsOwner && roleID != rbac.RoleUser {
		writeErr(w, http.StatusForbidden, "admin can only create regular users")
		return
	}
	if !rbac.RoleExists(db, roleID) {
		writeErr(w, 400, "unknown role")
		return
	}
	display := strings.TrimSpace(store.PyStr(req["display_name"]))
	if display == "" {
		display = username
	}
	enabled := 1
	if v, ok := req["enabled"]; ok {
		if store.PyTruthy(v) {
			enabled = 1
		} else {
			enabled = 0
		}
	}
	maxDevices := 2
	if n, ok := intVal(req["max_devices"]); ok && n >= 0 {
		maxDevices = n
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), rbac.BcryptCost)
	if err != nil {
		writeErr(w, 500, "hash failed")
		return
	}
	id := rbac.NewID()
	now := time.Now().Unix()
	err = rbac.CreateUser(db, id, username, display, string(hash), roleID, enabled != 0, maxDevices, store.PyTruthy(req["must_change_pw"]), now)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	nu, _ := rbac.UserByID(db, id)
	h.deps.Audit(r, actor, "user_create", "user", id, username+" role="+roleID)
	writeJSON(w, 200, map[string]any{"ok": true, "user": h.adminUserMap(db, nu)})
}

func (h *Handler) adminUpdateUser(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User, target *rbac.User) {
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
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	display := target.DisplayName
	if v, ok := req["display_name"]; ok {
		display = strings.TrimSpace(store.PyStr(v))
	}
	roleID := target.RoleID
	if v, ok := req["role_id"]; ok {
		roleID = rbac.ResolveRoleID(db, v)
	} else if v, ok := req["role"]; ok {
		roleID = rbac.ResolveRoleID(db, v)
	}
	if target.IsOwner && roleID != rbac.RoleOwner {
		writeErr(w, 400, "owner cannot be demoted")
		return
	}
	if !target.IsOwner && roleID == rbac.RoleOwner {
		writeErr(w, 400, "cannot promote to owner")
		return
	}
	if !actor.IsOwner && (target.RoleID == rbac.RoleAdmin || roleID != rbac.RoleUser) {
		writeErr(w, http.StatusForbidden, "admin can only modify regular users")
		return
	}
	if !rbac.RoleExists(db, roleID) {
		writeErr(w, 400, "unknown role")
		return
	}
	enabled := 0
	if target.Enabled {
		enabled = 1
	}
	if v, ok := req["enabled"]; ok {
		if store.PyTruthy(v) {
			enabled = 1
		} else {
			enabled = 0
		}
	}
	if target.IsOwner && enabled == 0 {
		writeErr(w, 400, "owner cannot be disabled")
		return
	}
	maxDevices := target.MaxDevices
	if n, ok := intVal(req["max_devices"]); ok && n >= 0 {
		maxDevices = n
	}
	must := 0
	if v, ok := req["must_change_pw"]; ok && store.PyTruthy(v) {
		must = 1
	}
	now := time.Now().Unix()
	err := rbac.UpdateUser(db, target.ID, display, roleID, enabled != 0, maxDevices, must != 0, now)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if pw := store.PyStr(req["password"]); pw != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), rbac.BcryptCost)
		if err == nil {
			rbac.SetPasswordHash(db, target.ID, string(hash), now)
			// A password change must invalidate existing sessions.
			rbac.RevokeSessions(db, target.ID, now)
		}
	}
	if enabled == 0 {
		rbac.RevokeSessions(db, target.ID, now)
	}
	nu, _ := rbac.UserByID(db, target.ID)
	h.deps.Audit(r, actor, "user_update", "user", target.ID, "role="+roleID+" enabled="+fmt.Sprint(enabled))
	writeJSON(w, 200, map[string]any{"ok": true, "user": h.adminUserMap(db, nu)})
}

func (h *Handler) adminDeleteUser(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User, target *rbac.User) {
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	if target.IsOwner {
		writeErr(w, 400, "owner cannot be deleted")
		return
	}
	if !actor.IsOwner && target.RoleID == rbac.RoleAdmin {
		writeErr(w, http.StatusForbidden, "admin cannot delete another admin")
		return
	}
	if actor.ID == target.ID {
		writeErr(w, 400, "cannot delete current user")
		return
	}
	now := time.Now().Unix()
	rbac.DeleteUser(db, target.ID)
	h.deps.Audit(r, actor, "user_delete", "user", target.ID, target.Username)
	writeJSON(w, 200, map[string]any{"ok": true, "deleted": target.ID, "at": now})
}

func (h *Handler) adminUserResetPW(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	target, err := rbac.UserByID(db, id)
	if err != nil || target == nil {
		writeErr(w, 404, "user not found")
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	if !actor.IsOwner && target.RoleID == rbac.RoleAdmin {
		writeErr(w, http.StatusForbidden, "admin cannot modify another admin")
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	pw := store.PyStr(req["password"])
	if pw == "" {
		writeErr(w, 400, "password required")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), rbac.BcryptCost)
	if err != nil {
		writeErr(w, 500, "hash failed")
		return
	}
	now := time.Now().Unix()
	rbac.SetPassword(db, id, string(hash), true, now)
	h.deps.Audit(r, actor, "user_reset_pw", "user", id, target.Username)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (h *Handler) adminUserLibraries(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User, id string) {
	target, err := rbac.UserByID(db, id)
	if err != nil || target == nil {
		writeErr(w, 404, "user not found")
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	if !actor.IsOwner && target.RoleID == rbac.RoleAdmin {
		writeErr(w, http.StatusForbidden, "admin cannot modify another admin")
		return
	}
	switch r.Method {
	case http.MethodGet:
		access := rbac.UserLibraries(db, id)
		out := []map[string]any{}
		for _, ref := range h.deps.CatalogLibraryRefs(false) {
			a := access[ref.PublicID]
			out = append(out, map[string]any{"library_public_id": ref.PublicID, "name": ref.Name, "can_view": a[0], "can_play": a[1]})
		}
		writeJSON(w, 200, map[string]any{"ok": true, "user_id": id, "libraries": out})
	case http.MethodPut, http.MethodPost:
		body, tooBig := readBody(r, 65536)
		if tooBig {
			writeErr(w, 413, "too large")
			return
		}
		req, ok := parseJSONBody(body)
		if !ok {
			writeErr(w, 400, "bad request")
			return
		}
		raw, _ := req["libraries"].([]any)
		now := time.Now().Unix()
		grants := make([]rbac.LibraryGrant, 0, len(raw))
		for _, x := range raw {
			m := store.AsMap(x)
			if m == nil {
				continue
			}
			pid := strings.TrimSpace(store.PyStr(firstAny(m["library_public_id"], m["public_id"], m["id"])))
			name := strings.TrimSpace(store.PyStr(m["name"]))
			if pid == "" && name != "" {
				pid = h.deps.CatalogLibraryPublicIDByName(name)
			}
			if pid == "" {
				continue
			}
			grants = append(grants, rbac.LibraryGrant{PublicID: pid, CanView: store.PyTruthy(m["can_view"]) || store.PyTruthy(m["can_play"]), CanPlay: store.PyTruthy(m["can_play"])})
		}
		if err := rbac.SetLibraries(db, id, grants, now); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		h.deps.Audit(r, actor, "library_access_update", "user", id, fmt.Sprintf("%d entries", len(raw)))
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 405, "method not allowed")
	}
}

func (h *Handler) adminRoles(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method not allowed")
		return
	}
	rows, err := db.Query(`select id,name,description,is_admin,is_system from role order by case id when 'owner' then 0 when 'admin' then 1 else 2 end, id`)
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
		pr, err := db.Query(`select permission_key from role_permission where role_id=? order by permission_key`, id)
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
	writeJSON(w, 200, map[string]any{"ok": true, "roles": out, "permissions": rbac.AllPermissions})
}

func (h *Handler) adminRolePermissions(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User, roleID string) {
	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query(`select permission_key from role_permission where role_id=? order by permission_key`, roleID)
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
		if roleID == rbac.RoleOwner {
			writeErr(w, 400, "owner permissions are fixed")
			return
		}
		var n int
		_ = db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&n)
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
		for _, p := range rbac.AllPermissions {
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
		if roleID == rbac.RoleAdmin {
			delete(perms, rbac.PermSystemSettings)
		}
		tx, err := db.Begin()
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
		h.deps.Audit(r, actor, "role_permissions_update", "role", roleID, fmt.Sprintf("%d permissions", len(perms)))
		writeJSON(w, 200, map[string]any{"ok": true, "role_id": roleID, "permissions": perms})
	default:
		writeErr(w, 405, "method not allowed")
	}
}

func (h *Handler) adminLibraries(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User) {
	if r.Method != http.MethodGet {
		writeErr(w, 405, "method not allowed")
		return
	}
	out := []map[string]any{}
	for _, ref := range h.deps.CatalogLibraryRefs(true) {
		out = append(out, map[string]any{"public_id": ref.PublicID, "name": ref.Name, "source": ref.Source, "root_path": ref.RootPath, "enabled": ref.Enabled, "items": ref.Items})
	}
	writeJSON(w, 200, map[string]any{"ok": true, "libraries": out})
}

func (h *Handler) adminAudit(w http.ResponseWriter, r *http.Request, db *sql.DB, actor *rbac.User) {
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
	rows, err := db.Query(`select a.id,a.user_id,coalesce(u.username,''),a.action,a.target_type,a.target_id,a.detail,a.ip,a.user_agent,a.created_at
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

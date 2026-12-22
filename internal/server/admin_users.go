package server

import (
	"database/sql"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"mma/internal/store"
	"net/http"
	"strings"
	"time"
)

// ---- admin API ----

func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	u := currentAuthUser(r)
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "state db unavailable"})
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/"), "/")
	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 1 && parts[0] == "users":
		s.adminUsers(w, r, st, u, "")
	case len(parts) == 2 && parts[0] == "users":
		s.adminUsers(w, r, st, u, parts[1])
	case len(parts) == 3 && parts[0] == "users" && parts[2] == "reset-pw":
		s.adminUserResetPW(w, r, st, u, parts[1])
	case len(parts) == 3 && parts[0] == "users" && parts[2] == "libraries":
		s.adminUserLibraries(w, r, st, u, parts[1])
	case len(parts) == 1 && parts[0] == "roles":
		s.adminRoles(w, r, st, u)
	case len(parts) == 3 && parts[0] == "roles" && parts[2] == "permissions":
		s.adminRolePermissions(w, r, st, u, parts[1])
	case len(parts) == 1 && parts[0] == "libraries":
		s.adminLibraries(w, r, st, u)
	case len(parts) == 1 && parts[0] == "audit":
		s.adminAudit(w, r, st, u)
	default:
		writeErr(w, 404, "not found")
	}
}

func (s *Server) adminUserMap(db *sql.DB, u *AuthUser) map[string]any {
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
		rows, err := db.Query(`select library_public_id,can_view,can_play from library_access where user_id=?`, u.ID)
		if err == nil {
			for rows.Next() {
				var pid string
				var cv, cp int
				if rows.Scan(&pid, &cv, &cp) == nil {
					libs = append(libs, map[string]any{"library_public_id": pid, "name": s.catalogLibraryNameByPublicID(pid), "can_view": cv != 0, "can_play": cp != 0})
				}
			}
			rows.Close()
		}
		out["libraries"] = libs
	}
	return out
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, id string) {
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			rows, err := st.db.Query(`select u.id from users u order by u.is_owner desc, u.created_at, u.username`)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			var ids []string
			for rows.Next() {
				var x string
				if rows.Scan(&x) == nil {
					ids = append(ids, x)
				}
			}
			rows.Close()
			out := []map[string]any{}
			for _, x := range ids {
				if u, err := s.userByID(st.db, x); err == nil {
					out = append(out, s.adminUserMap(st.db, u))
				}
			}
			writeJSON(w, 200, map[string]any{"ok": true, "users": out})
			return
		case http.MethodPost:
			s.adminCreateUser(w, r, st, actor)
			return
		default:
			writeErr(w, 405, "method not allowed")
			return
		}
	}
	target, err := s.userByID(st.db, id)
	if err != nil || target == nil {
		writeErr(w, 404, "user not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"ok": true, "user": s.adminUserMap(st.db, target)})
	case http.MethodPatch, http.MethodPost:
		s.adminUpdateUser(w, r, st, actor, target)
	case http.MethodDelete:
		s.adminDeleteUser(w, r, st, actor, target)
	default:
		writeErr(w, 405, "method not allowed")
	}
}

func resolveRoleID(db *sql.DB, v any) string {
	raw := strings.TrimSpace(store.PyStr(v))
	if raw == "" {
		return roleUser
	}
	switch raw {
	case roleOwner, roleAdmin, roleUser:
		return raw
	}
	var id string
	_ = db.QueryRow(`select id from role where id=? or name=? limit 1`, raw, raw).Scan(&id)
	if id != "" {
		return id
	}
	return raw
}

func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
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
	roleID := resolveRoleID(st.db, firstAny(req["role_id"], req["role"]))
	if roleID == roleOwner {
		writeErr(w, 400, "cannot create another owner")
		return
	}
	if !actor.IsOwner && roleID != roleUser {
		writeErr(w, http.StatusForbidden, "admin can only create regular users")
		return
	}
	var roleCount int
	_ = st.db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&roleCount)
	if roleCount == 0 {
		writeErr(w, 400, "unknown role")
		return
	}
	display := strings.TrimSpace(store.PyStr(req["display_name"]))
	if display == "" {
		display = username
	}
	enabled := 1
	if v, ok := req["enabled"]; ok {
		if pyTruthy(v) {
			enabled = 1
		} else {
			enabled = 0
		}
	}
	maxDevices := 2
	if n, ok := intVal(req["max_devices"]); ok && n >= 0 {
		maxDevices = n
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		writeErr(w, 500, "hash failed")
		return
	}
	id := newOpaqueID()
	now := time.Now().Unix()
	_, err = st.db.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values(?,?,?,?,?,?,?,0,?,?,?)`, id, username, display, string(hash), roleID, enabled, maxDevices, pyTruthy(req["must_change_pw"]), now, now)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	nu, _ := s.userByID(st.db, id)
	s.audit(r, actor, "user_create", "user", id, username+" role="+roleID)
	writeJSON(w, 200, map[string]any{"ok": true, "user": s.adminUserMap(st.db, nu)})
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, target *AuthUser) {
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
		roleID = resolveRoleID(st.db, v)
	} else if v, ok := req["role"]; ok {
		roleID = resolveRoleID(st.db, v)
	}
	if target.IsOwner && roleID != roleOwner {
		writeErr(w, 400, "owner cannot be demoted")
		return
	}
	if !target.IsOwner && roleID == roleOwner {
		writeErr(w, 400, "cannot promote to owner")
		return
	}
	if !actor.IsOwner && (target.RoleID == roleAdmin || roleID != roleUser) {
		writeErr(w, http.StatusForbidden, "admin can only modify regular users")
		return
	}
	var roleCount int
	_ = st.db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&roleCount)
	if roleCount == 0 {
		writeErr(w, 400, "unknown role")
		return
	}
	enabled := 0
	if target.Enabled {
		enabled = 1
	}
	if v, ok := req["enabled"]; ok {
		if pyTruthy(v) {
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
	if v, ok := req["must_change_pw"]; ok && pyTruthy(v) {
		must = 1
	}
	now := time.Now().Unix()
	_, err := st.db.Exec(`update users set display_name=?,role_id=?,enabled=?,max_devices=?,must_change_pw=?,updated_at=? where id=?`,
		display, roleID, enabled, maxDevices, must, now, target.ID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if pw := store.PyStr(req["password"]); pw != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
		if err == nil {
			_, _ = st.db.Exec(`update users set pw_hash=?, updated_at=? where id=?`, string(hash), now, target.ID)
			// A password change must invalidate existing sessions.
			_, _ = st.db.Exec(`update session_token set revoked_at=? where user_id=? and revoked_at=0`, now, target.ID)
		}
	}
	if enabled == 0 {
		_, _ = st.db.Exec(`update session_token set revoked_at=? where user_id=? and revoked_at=0`, now, target.ID)
	}
	nu, _ := s.userByID(st.db, target.ID)
	s.audit(r, actor, "user_update", "user", target.ID, "role="+roleID+" enabled="+fmt.Sprint(enabled))
	writeJSON(w, 200, map[string]any{"ok": true, "user": s.adminUserMap(st.db, nu)})
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, target *AuthUser) {
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	if target.IsOwner {
		writeErr(w, 400, "owner cannot be deleted")
		return
	}
	if !actor.IsOwner && target.RoleID == roleAdmin {
		writeErr(w, http.StatusForbidden, "admin cannot delete another admin")
		return
	}
	if actor.ID == target.ID {
		writeErr(w, 400, "cannot delete current user")
		return
	}
	now := time.Now().Unix()
	_, _ = st.db.Exec(`delete from library_access where user_id=?`, target.ID)
	_, _ = st.db.Exec(`delete from session_token where user_id=?`, target.ID)
	_, _ = st.db.Exec(`delete from users where id=?`, target.ID)
	_, _ = st.db.Exec(`delete from play_progress where user_key=?`, target.ID)
	_, _ = st.db.Exec(`delete from play_history where user_key=?`, target.ID)
	_, _ = st.db.Exec(`delete from item_user where user_key=?`, target.ID)
	_, _ = st.db.Exec(`delete from media_user where user_key=?`, target.ID)
	s.audit(r, actor, "user_delete", "user", target.ID, target.Username)
	writeJSON(w, 200, map[string]any{"ok": true, "deleted": target.ID, "at": now})
}

func (s *Server) adminUserResetPW(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, id string) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	target, err := s.userByID(st.db, id)
	if err != nil || target == nil {
		writeErr(w, 404, "user not found")
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	if !actor.IsOwner && target.RoleID == roleAdmin {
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
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		writeErr(w, 500, "hash failed")
		return
	}
	now := time.Now().Unix()
	_, _ = st.db.Exec(`update users set pw_hash=?,must_change_pw=1,updated_at=? where id=?`, string(hash), now, id)
	_, _ = st.db.Exec(`update session_token set revoked_at=? where user_id=? and revoked_at=0`, now, id)
	s.audit(r, actor, "user_reset_pw", "user", id, target.Username)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) adminUserLibraries(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, id string) {
	target, err := s.userByID(st.db, id)
	if err != nil || target == nil {
		writeErr(w, 404, "user not found")
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeErr(w, http.StatusForbidden, "cannot modify owner")
		return
	}
	if !actor.IsOwner && target.RoleID == roleAdmin {
		writeErr(w, http.StatusForbidden, "admin cannot modify another admin")
		return
	}
	switch r.Method {
	case http.MethodGet:
		access := map[string][2]bool{}
		rows, err := st.db.Query(`select library_public_id,can_view,can_play from library_access where user_id=?`, id)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": true, "user_id": id, "libraries": []any{}})
			return
		}
		for rows.Next() {
			var pid string
			var cv, cp int
			if rows.Scan(&pid, &cv, &cp) == nil {
				access[pid] = [2]bool{cv != 0, cp != 0}
			}
		}
		rows.Close()
		out := []map[string]any{}
		for _, ref := range s.catalogLibraryRefs(false) {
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
		tx, err := st.db.Begin()
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`delete from library_access where user_id=?`, id); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		for _, x := range raw {
			m := store.AsMap(x)
			if m == nil {
				continue
			}
			pid := strings.TrimSpace(store.PyStr(firstAny(m["library_public_id"], m["public_id"], m["id"])))
			name := strings.TrimSpace(store.PyStr(m["name"]))
			if pid == "" && name != "" {
				pid = s.catalogLibraryPublicIDByName(name)
			}
			if pid == "" {
				continue
			}
			cv, cp := 0, 0
			if pyTruthy(m["can_view"]) || pyTruthy(m["can_play"]) {
				cv = 1
			}
			if pyTruthy(m["can_play"]) {
				cp = 1
			}
			_, _ = tx.Exec(`insert into library_access(user_id,library_public_id,can_view,can_play,created_at)
				values(?,?,?,?,?) on conflict(user_id,library_public_id) do update set can_view=excluded.can_view,can_play=excluded.can_play`,
				id, pid, cv, cp, now)
		}
		if err := tx.Commit(); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		s.audit(r, actor, "library_access_update", "user", id, fmt.Sprintf("%d entries", len(raw)))
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 405, "method not allowed")
	}
}

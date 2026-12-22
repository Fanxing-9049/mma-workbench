package server

import (
	"database/sql"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"mma/internal/rbac"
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
		for pid, flags := range rbac.UserLibraries(db, u.ID) {
			libs = append(libs, map[string]any{"library_public_id": pid, "name": s.catalogLibraryNameByPublicID(pid), "can_view": flags[0], "can_play": flags[1]})
		}
		out["libraries"] = libs
	}
	return out
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, id string) {
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			ids := rbac.ListUserIDs(st.db)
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
	roleID := rbac.ResolveRoleID(st.db, firstAny(req["role_id"], req["role"]))
	if roleID == roleOwner {
		writeErr(w, 400, "cannot create another owner")
		return
	}
	if !actor.IsOwner && roleID != roleUser {
		writeErr(w, http.StatusForbidden, "admin can only create regular users")
		return
	}
	if !rbac.RoleExists(st.db, roleID) {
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
	id := rbac.NewID()
	now := time.Now().Unix()
	err = rbac.CreateUser(st.db, id, username, display, string(hash), roleID, enabled != 0, maxDevices, pyTruthy(req["must_change_pw"]), now)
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
		roleID = rbac.ResolveRoleID(st.db, v)
	} else if v, ok := req["role"]; ok {
		roleID = rbac.ResolveRoleID(st.db, v)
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
	if !rbac.RoleExists(st.db, roleID) {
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
	err := rbac.UpdateUser(st.db, target.ID, display, roleID, enabled != 0, maxDevices, must != 0, now)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if pw := store.PyStr(req["password"]); pw != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
		if err == nil {
			rbac.SetPasswordHash(st.db, target.ID, string(hash), now)
			// A password change must invalidate existing sessions.
			rbac.RevokeSessions(st.db, target.ID, now)
		}
	}
	if enabled == 0 {
		rbac.RevokeSessions(st.db, target.ID, now)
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
	rbac.DeleteUser(st.db, target.ID)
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
	rbac.SetPassword(st.db, id, string(hash), true, now)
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
		access := rbac.UserLibraries(st.db, id)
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
		grants := make([]rbac.LibraryGrant, 0, len(raw))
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
			grants = append(grants, rbac.LibraryGrant{PublicID: pid, CanView: pyTruthy(m["can_view"]) || pyTruthy(m["can_play"]), CanPlay: pyTruthy(m["can_play"])})
		}
		if err := rbac.SetLibraries(st.db, id, grants, now); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		s.audit(r, actor, "library_access_update", "user", id, fmt.Sprintf("%d entries", len(raw)))
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeErr(w, 405, "method not allowed")
	}
}

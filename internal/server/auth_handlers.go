package server

import (
	"encoding/json"
	"golang.org/x/crypto/bcrypt"
	"mma/internal/auth"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeJSON(w, 413, map[string]any{"ok": false, "error": "too large"})
		return
	}
	var req struct {
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "bad request"})
		return
	}
	if s.writeLoginBlocked(w, r, req.User) {
		return
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "state db unavailable"})
		return
	}
	u, hash, err := s.userByUsername(st.db, req.User)
	if err != nil || u == nil || !u.Enabled {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, req.User)
		s.audit(r, nil, "login_failed", "user", strings.TrimSpace(req.User), "unknown or disabled user")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "用户名或密码错误"})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Pass)) != nil {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, req.User)
		s.audit(r, nil, "login_failed", "user", u.ID, "bad password")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "用户名或密码错误"})
		return
	}
	s.loginSucceeded(r, req.User)
	tok, err := s.createSession(st.db, u, "web", "", "", r.UserAgent())
	if err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "session create failed"})
		return
	}
	now := time.Now().Unix()
	_, _ = st.db.Exec(`update users set last_login_at=?, updated_at=? where id=?`, now, now, u.ID)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL / time.Second),
	})
	s.audit(r, u, "login", "user", u.ID, "web login")
	writeJSON(w, 200, map[string]any{"ok": true, "user": u.Username, "id": u.ID, "role": u.RoleID, "is_owner": u.IsOwner, "must_change_pw": u.MustChangePW})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		writeJSON(w, 200, map[string]any{"ok": true, "user": "", "auth": false})
		return
	}
	u := s.sessionUser(r)
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	writeJSON(w, 200, map[string]any{
		"ok": true, "auth": true, "user": u.Username, "id": u.ID, "display_name": u.DisplayName,
		"role": u.RoleID, "role_name": u.RoleName, "is_owner": u.IsOwner, "is_admin": u.IsAdmin,
		"must_change_pw": u.MustChangePW,
		"permissions":    u.PermissionList(), "libraries": s.accessibleLibraryNames(u),
	})
}

// handleChangePW lets the signed-in user change their own password
// (POST /api/me/password {"old": "...", "new": "..."}).
func (s *Server) handleChangePW(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	u := s.sessionUser(r)
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "state db unavailable"})
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeJSON(w, 413, map[string]any{"ok": false, "error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "bad request"})
		return
	}
	oldPW, newPW := auth.PasswordChangeFields(req)
	if msg := auth.ValidatePasswordChange(oldPW, newPW); msg != "" {
		writeJSON(w, 400, map[string]any{"ok": false, "error": msg})
		return
	}
	var hash string
	if err := st.db.QueryRow(`select pw_hash from users where id=?`, u.ID).Scan(&hash); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "lookup failed"})
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(oldPW)) != nil {
		time.Sleep(150 * time.Millisecond)
		s.audit(r, u, "change_pw_failed", "user", u.ID, "bad old password")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "原密码错误"})
		return
	}
	nh, err := bcrypt.GenerateFromPassword([]byte(newPW), bcryptCost)
	if err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "hash failed"})
		return
	}
	now := time.Now().Unix()
	_, _ = st.db.Exec(`update users set pw_hash=?,must_change_pw=0,updated_at=? where id=?`, string(nh), now, u.ID)
	// Keep the current session, revoke every other one.
	curHash := ""
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		curHash = sessionHash(c.Value)
	}
	if curHash != "" {
		_, _ = st.db.Exec(`update session_token set revoked_at=? where user_id=? and revoked_at=0 and token_hash<>?`, now, u.ID, curHash)
	} else {
		_, _ = st.db.Exec(`update session_token set revoked_at=? where user_id=? and revoked_at=0`, now, u.ID)
	}
	s.audit(r, u, "change_pw", "user", u.ID, "")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	u := s.sessionUser(r)
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		if st := s.ensureAuthStore(); st != nil && st.db != nil {
			_, _ = st.db.Exec(`update session_token set revoked_at=? where token_hash=?`, time.Now().Unix(), sessionHash(c.Value))
		}
	}
	if u != nil {
		s.audit(r, u, "logout", "user", u.ID, "")
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authEnabled() {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		if ep, isEmby := normalizeEmbyPath(p); isEmby {
			if embyPublicPath(ep) {
				next.ServeHTTP(w, r)
				return
			}
			tok := embyTokenFromRequest(r)
			var u *AuthUser
			if tok != "" {
				u = s.embyUserByToken(tok)
			}
			if s.authEnabled() {
				if u == nil {
					s.logEmbyAccess(r, http.StatusUnauthorized, 0)
					writeErr(w, http.StatusUnauthorized, "Unauthorized")
					return
				}
				if !u.Can(permEmbyAccess) {
					s.logEmbyAccess(r, http.StatusForbidden, 0)
					writeErr(w, http.StatusForbidden, "Forbidden")
					return
				}
				if tok != "" {
					if c, err := r.Cookie(embyCookieName); err != nil || c.Value != tok {
						setEmbyAuthCookie(w, tok)
					}
				}
				r = withAuthUser(r, u)
			} else if u != nil {
				r = withAuthUser(r, u)
			}
			next.ServeHTTP(w, r)
			return
		}
		switch {
		case strings.HasPrefix(p, "/debug/pprof"):
			u := s.sessionUser(r)
			if u == nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
				return
			}
			if !u.Can(permSystemSettings) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden", "permission": permSystemSettings})
				return
			}
			r = withAuthUser(r, u)
			next.ServeHTTP(w, r)
			return
		case isPublicAPIRoute(r.Method, p):
			next.ServeHTTP(w, r)
			return
		case p == "/" || p == "/index.html":
			if s.sessionUser(r) == nil {
				writeRaw(w, http.StatusOK, "text/html; charset=utf-8", []byte(loginPageHTML))
				return
			}
			next.ServeHTTP(w, r)
			return
		case strings.HasPrefix(p, "/api/"), p == "/img":
			u := s.sessionUser(r)
			if u == nil {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
				return
			}
			// Users flagged must_change_pw can only read their profile, change
			// the password, or log out until they do.
			if u.MustChangePW && p != "/api/me" && p != "/api/me/password" && p != "/api/logout" {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "must_change_pw", "must_change_pw": true})
				return
			}
			if perm := s.routePermission(r); perm != "" && !u.Can(perm) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden", "permission": perm})
				return
			}
			r = withAuthUser(r, u)
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

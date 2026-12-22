package server

import (
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (s *Server) embySystemInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"Id": s.embyCompatServerID(), "ServerName": "MMA", "Version": embyCompatVersion,
		"ProductName": "Emby Server", "OperatingSystem": "Linux", "StartupWizardCompleted": true,
		"LocalAddress": "", "WanAddress": "", "HasPendingRestart": false,
	})
}

func (s *Server) embyAuthenticate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 8192)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	username, pw := "", ""
	ctype := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ctype, "application/x-www-form-urlencoded") {
		vals, _ := url.ParseQuery(string(body))
		username = catFirst(vals.Get("Username"), vals.Get("username"), vals.Get("user"))
		pw = catFirst(vals.Get("Pw"), vals.Get("pw"), vals.Get("Password"), vals.Get("pass"))
	} else {
		m, ok := parseJSONBody(body)
		if !ok {
			m = map[string]any{}
		}
		pick := func(keys ...string) string {
			for _, k := range keys {
				if v, ok := m[k].(string); ok && v != "" {
					return v
				}
			}
			return ""
		}
		username = pick("Username", "username", "user")
		pw = pick("Pw", "pw", "Password", "password", "pass")
	}
	if username == "" {
		username = catFirst(r.URL.Query().Get("Username"), r.URL.Query().Get("user"))
		pw = catFirst(pw, r.URL.Query().Get("Pw"), r.URL.Query().Get("pass"))
	}
	if s.writeLoginBlocked(w, r, username) {
		return
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		writeErr(w, 500, "state db unavailable")
		return
	}
	u, hash, err := s.userByUsername(st.db, username)
	if err != nil || u == nil || !u.Enabled {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, username)
		s.audit(r, nil, "login_failed", "user", strings.TrimSpace(username), "emby unknown or disabled user")
		writeErr(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) != nil {
		time.Sleep(150 * time.Millisecond)
		s.loginFailed(r, username)
		s.audit(r, nil, "login_failed", "user", u.ID, "emby bad password")
		writeErr(w, http.StatusUnauthorized, "Invalid username or password")
		return
	}
	s.loginSucceeded(r, username)
	devID := catFirst(r.Header.Get("X-Emby-Device-Id"), r.Header.Get("X-Emby-DeviceId"))
	devName := catFirst(r.Header.Get("X-Emby-Device-Name"), r.Header.Get("X-Emby-Device"), r.UserAgent())
	client := catFirst(r.Header.Get("X-Emby-Client"), "Emby Compat")
	tok, err := s.createSession(st.db, u, "emby", devID, devName, client)
	if err != nil {
		writeErr(w, 500, "session create failed")
		return
	}
	now := time.Now().Unix()
	_, _ = st.db.Exec(`update users set last_login_at=?, updated_at=? where id=?`, now, now, u.ID)
	s.audit(r, u, "login", "user", u.ID, "emby login")
	setEmbyAuthCookie(w, tok)
	writeJSON(w, 200, map[string]any{
		"AccessToken": tok,
		"ServerId":    s.embyCompatServerID(),
		"User":        s.embyUserDTO(u),
		"SessionInfo": map[string]any{
			"Id": newOpaqueID(), "UserId": u.ID, "UserName": u.Username,
			"DeviceId": devID, "DeviceName": devName, "Client": client,
			"PlayableMediaTypes": []string{"Video"}, "SupportedCommands": []string{"Play", "Pause", "Stop", "Seek"},
		},
	})
}

func (s *Server) embyRequireAuth(w http.ResponseWriter, r *http.Request) bool {
	if !s.authEnabled() {
		return true
	}
	u := currentAuthUser(r)
	if u == nil {
		writeErr(w, http.StatusUnauthorized, "Unauthorized")
		return false
	}
	if !u.Can(permEmbyAccess) {
		writeErr(w, http.StatusForbidden, "Forbidden")
		return false
	}
	return true
}

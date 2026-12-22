package server

import (
	"database/sql"
	"mma/internal/auth"
	"net/http"
	"strings"
	"time"
)

func (s *Server) authEnabled() bool {
	if strings.TrimSpace(s.cfg.AuthUser) != "" && s.cfg.AuthPass != "" {
		return true
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return false
	}
	var n int
	if err := st.db.QueryRow(`select count(*) from users`).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

func (s *Server) userByID(db *sql.DB, id string) (*AuthUser, error) {
	if db == nil || id == "" {
		return nil, sql.ErrNoRows
	}
	row := db.QueryRow(`select u.id,u.username,u.display_name,u.role_id,r.name,r.is_admin,u.enabled,u.max_devices,u.is_owner,u.must_change_pw
		from users u left join role r on r.id=u.role_id where u.id=?`, id)
	return scanAuthUser(db, row)
}

func (s *Server) userByUsername(db *sql.DB, name string) (*AuthUser, string, error) {
	if db == nil || strings.TrimSpace(name) == "" {
		return nil, "", sql.ErrNoRows
	}
	row := db.QueryRow(`select u.id,u.username,u.display_name,u.role_id,r.name,r.is_admin,u.enabled,u.max_devices,u.is_owner,u.must_change_pw,u.pw_hash
		from users u left join role r on r.id=u.role_id where u.username=? collate nocase`, strings.TrimSpace(name))
	var hash string
	u, err := scanAuthUserWithExtra(db, row, &hash)
	return u, hash, err
}

func scanAuthUser(db *sql.DB, row *sql.Row) (*AuthUser, error) {
	return scanAuthUserWithExtra(db, row, nil)
}

func scanAuthUserWithExtra(db *sql.DB, row *sql.Row, hash *string) (*AuthUser, error) {
	var u AuthUser
	var roleName sql.NullString
	var isAdmin, enabled, isOwner int
	var maxDevices, mustChange int
	var err error
	if hash != nil {
		err = row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.RoleID, &roleName, &isAdmin, &enabled, &maxDevices, &isOwner, &mustChange, hash)
	} else {
		err = row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.RoleID, &roleName, &isAdmin, &enabled, &maxDevices, &isOwner, &mustChange)
	}
	if err != nil {
		return nil, err
	}
	u.MustChangePW = mustChange != 0
	u.RoleName = roleName.String
	u.IsAdmin = isAdmin != 0
	u.Enabled = enabled != 0
	u.MaxDevices = maxDevices
	u.IsOwner = isOwner != 0
	u.Permissions = map[string]bool{}
	if db != nil {
		rows, err := db.Query(`select permission_key from role_permission where role_id=?`, u.RoleID)
		if err == nil {
			for rows.Next() {
				var p string
				if rows.Scan(&p) == nil {
					u.Permissions[p] = true
				}
			}
			rows.Close()
		}
	}
	if u.IsOwner {
		for _, p := range allPermissions {
			u.Permissions[p] = true
		}
	}
	return &u, nil
}

func sessionHash(tok string) string { return auth.HashToken(tok) }

// touchSession throttles session last_seen_at writes to at most once per minute
// per token. Updating on every request caused avoidable SQLite write contention.
func (s *Server) touchSession(db *sql.DB, tokHash string, now int64) {
	s.sessionSeenMu.Lock()
	if s.sessionSeen == nil {
		s.sessionSeen = map[string]int64{}
	}
	last := s.sessionSeen[tokHash]
	doUpdate := now-last >= 60
	if doUpdate {
		if len(s.sessionSeen) > 4096 {
			s.sessionSeen = map[string]int64{}
		}
		s.sessionSeen[tokHash] = now
	}
	s.sessionSeenMu.Unlock()
	if doUpdate && db != nil {
		_, _ = db.Exec(`update session_token set last_seen_at=? where token_hash=?`, now, tokHash)
	}
}

func (s *Server) createSession(db *sql.DB, u *AuthUser, kind, deviceID, deviceName, client string) (string, error) {
	tok, err := newSessionToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	nowUnix := now.Unix()
	// Housekeeping: drop sessions that expired long ago or were revoked a while back.
	_, _ = db.Exec(`delete from session_token where expires_at<? or (revoked_at>0 and revoked_at<?)`,
		now.Add(-30*24*time.Hour).Unix(), now.Add(-7*24*time.Hour).Unix())
	// Enforce users.max_devices: evict the least recently used sessions so a
	// new login always succeeds while the active count stays within the limit.
	if u != nil && !u.IsOwner && u.MaxDevices > 0 {
		var active int
		_ = db.QueryRow(`select count(*) from session_token where user_id=? and revoked_at=0 and expires_at>?`, u.ID, nowUnix).Scan(&active)
		excess := active - u.MaxDevices + 1
		if excess > 0 {
			rows, qerr := db.Query(`select token_hash from session_token where user_id=? and revoked_at=0 and expires_at>? order by last_seen_at asc, created_at asc limit ?`, u.ID, nowUnix, excess)
			if qerr == nil {
				var hashes []string
				for rows.Next() {
					var h string
					if rows.Scan(&h) == nil {
						hashes = append(hashes, h)
					}
				}
				rows.Close()
				for _, h := range hashes {
					_, _ = db.Exec(`update session_token set revoked_at=? where token_hash=? and revoked_at=0`, nowUnix, h)
				}
			}
		}
	}
	_, err = db.Exec(`insert into session_token(token_hash,user_id,kind,device_id,device_name,client,created_at,last_seen_at,expires_at,revoked_at)
		values(?,?,?,?,?,?,?,?,?,0)`, sessionHash(tok), u.ID, kind, deviceID, deviceName, client, nowUnix, nowUnix, now.Add(sessionTTL).Unix())
	if err != nil {
		return "", err
	}
	return tok, nil
}

func (s *Server) sessionUser(r *http.Request) *AuthUser {
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return nil
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	now := time.Now().Unix()
	hash := sessionHash(c.Value)
	row := st.db.QueryRow(`select u.id,u.username,u.display_name,u.role_id,r.name,r.is_admin,u.enabled,u.max_devices,u.is_owner,u.must_change_pw
		from session_token t join users u on u.id=t.user_id left join role r on r.id=u.role_id
		where t.token_hash=? and t.revoked_at=0 and t.expires_at>? and u.enabled=1 limit 1`, hash, now)
	u, err := scanAuthUser(st.db, row)
	if err != nil {
		return nil
	}
	s.touchSession(st.db, hash, now)
	return u
}

func (s *Server) reqUserKey(r *http.Request) string {
	if u := currentAuthUser(r); u != nil {
		return u.ID
	}
	return "default"
}

func (s *Server) audit(r *http.Request, u *AuthUser, action, targetType, targetID, detail string) {
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return
	}
	uid := ""
	if u != nil {
		uid = u.ID
	}
	ip := loginClientIP(r)
	_, _ = st.db.Exec(`insert into audit_log(user_id,action,target_type,target_id,detail,ip,user_agent,created_at)
		values(?,?,?,?,?,?,?,?)`, uid, action, targetType, targetID, detail, ip, r.UserAgent(), time.Now().Unix())
	// Mirror audit entries into the unified event stream.
	lvl := "info"
	cat := "auth"
	switch {
	case action == "login_failed", action == "login_blocked", action == "change_pw_failed":
		lvl = "warn"
	}
	switch {
	case strings.HasPrefix(action, "user_"), strings.HasPrefix(action, "role_"), strings.HasPrefix(action, "library_access"):
		cat = "user"
	case action == "logout":
		cat = "auth"
	}
	msg := action
	if detail != "" {
		msg = action + ": " + detail
	}
	data := map[string]any{"user_id": uid, "ip": ip, "target_type": targetType, "target_id": targetID}
	s.emit(lvl, cat, "audit."+action, msg, data)
}

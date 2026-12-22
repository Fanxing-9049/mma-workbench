package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"mma/internal/auth"
	"mma/internal/store"
)

const (
	bcryptCost = 12

	roleOwner = "owner"
	roleAdmin = "admin"
	roleUser  = "user"

	permLibraryView    = "library.view"
	permLibraryPlay    = "library.play"
	permLibraryManage  = "library.manage"
	permLibraryScan    = "library.scan"
	permMetadataEdit   = "metadata.edit"
	permUserManage     = "user.manage"
	permSystemSettings = "system.settings"
	permLogsView       = "logs.view"
	permEmbyAccess     = "emby.access"

	sessionCookieName = authCookieName
	sessionTTL        = 30 * 24 * time.Hour
)

var allPermissions = []string{
	permLibraryView,
	permLibraryPlay,
	permLibraryManage,
	permLibraryScan,
	permMetadataEdit,
	permUserManage,
	permSystemSettings,
	permLogsView,
	permEmbyAccess,
}

var permissionDescriptions = map[string]string{
	permLibraryView:    "查看媒体库与条目",
	permLibraryPlay:    "播放媒体库内容",
	permLibraryManage:  "新增/删除/排序媒体库",
	permLibraryScan:    "触发目录扫描与监听开关",
	permMetadataEdit:   "编辑元数据/合集/缺口/MDC 任务",
	permUserManage:     "管理用户、角色与媒体库授权",
	permSystemSettings: "修改系统设置与配置",
	permLogsView:       "查看运行日志与审计日志",
	permEmbyAccess:     "使用 Emby 兼容访问入口",
}

var rolePermissions = map[string][]string{
	roleOwner: allPermissions,
	roleAdmin: {
		permLibraryView, permLibraryPlay, permLibraryManage, permLibraryScan,
		permMetadataEdit, permUserManage, permLogsView, permEmbyAccess,
	},
	roleUser: {
		permLibraryView, permLibraryPlay, permEmbyAccess,
	},
}

const rbacSchema = `
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT);
CREATE TABLE IF NOT EXISTS role (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  is_admin INTEGER NOT NULL DEFAULT 0,
  is_system INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS permission (
  key TEXT PRIMARY KEY,
  description TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS role_permission (
  role_id TEXT NOT NULL,
  permission_key TEXT NOT NULL,
  PRIMARY KEY (role_id, permission_key)
);
CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL COLLATE NOCASE UNIQUE,
  display_name TEXT NOT NULL DEFAULT '',
  pw_hash TEXT NOT NULL,
  role_id TEXT NOT NULL DEFAULT 'user',
  enabled INTEGER NOT NULL DEFAULT 1,
  max_devices INTEGER NOT NULL DEFAULT 2,
  is_owner INTEGER NOT NULL DEFAULT 0,
  must_change_pw INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0,
  last_login_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS library_access (
  user_id TEXT NOT NULL,
  library_public_id TEXT NOT NULL,
  can_view INTEGER NOT NULL DEFAULT 0,
  can_play INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, library_public_id)
);
CREATE TABLE IF NOT EXISTS session_token (
  token_hash TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'web',
  device_id TEXT NOT NULL DEFAULT '',
  device_name TEXT NOT NULL DEFAULT '',
  client TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0,
  last_seen_at INTEGER NOT NULL DEFAULT 0,
  expires_at INTEGER NOT NULL DEFAULT 0,
  revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_session_token_user ON session_token(user_id);
CREATE TABLE IF NOT EXISTS audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target_type TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_log(created_at);
CREATE TABLE IF NOT EXISTS webhook_delivery (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL DEFAULT 0,
  event_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL DEFAULT '',
  level TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  endpoint TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  ok INTEGER NOT NULL DEFAULT 0,
  status INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  attempts INTEGER NOT NULL DEFAULT 0,
  duration_ms INTEGER NOT NULL DEFAULT 0,
  payload TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_webhook_delivery_ts ON webhook_delivery(ts);
`

type authStore struct {
	db   *sql.DB
	path string
	err  error
}

type AuthUser struct {
	ID           string          `json:"id"`
	Username     string          `json:"username"`
	DisplayName  string          `json:"display_name"`
	RoleID       string          `json:"role_id"`
	RoleName     string          `json:"role_name"`
	IsOwner      bool            `json:"is_owner"`
	IsAdmin      bool            `json:"is_admin"`
	Enabled      bool            `json:"enabled"`
	MaxDevices   int             `json:"max_devices"`
	MustChangePW bool            `json:"must_change_pw"`
	Permissions  map[string]bool `json:"permissions"`
}

func (u *AuthUser) Can(perm string) bool {
	if u == nil {
		return true
	}
	if u.IsOwner {
		return true
	}
	return u.Permissions[perm]
}

func (u *AuthUser) PermissionList() []string {
	if u == nil {
		return nil
	}
	out := make([]string, 0, len(u.Permissions))
	for p, ok := range u.Permissions {
		if ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

type authUserCtxKey struct{}

func currentAuthUser(r *http.Request) *AuthUser {
	if r == nil {
		return nil
	}
	u, _ := r.Context().Value(authUserCtxKey{}).(*AuthUser)
	return u
}

func withAuthUser(r *http.Request, u *AuthUser) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), authUserCtxKey{}, u))
}

func newOpaqueID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// catalogDBPath is the rebuildable index database (items, media files, FTS).
func (s *Server) catalogDBPath() string {
	return store.ResolveCatalogPath(s.cfg.DataDir, s.cfg.CatalogDB)
}

// stateDBPath is the durable state database (users, sessions, audit, webhook
// delivery, library access). It is always a separate file from the catalog.
func (s *Server) stateDBPath() string {
	return store.ResolveStatePath(s.cfg.DataDir, s.cfg.StateDB, s.cfg.CatalogDB)
}

func (s *Server) ensureAuthStore() *authStore {
	s.authOnce.Do(func() {
		st := &authStore{}
		s.auth = st
		path := s.stateDBPath()
		st.path = path
		if path == "" {
			st.err = errors.New("no state database path")
			return
		}
		store.EnsureDir(path)
		db, err := store.OpenRW(path)
		if err != nil {
			st.err = err
			warnf("[rbac] open state db failed: %v", err)
			return
		}
		if _, err := db.Exec(rbacSchema); err != nil {
			st.err = err
			_ = db.Close()
			warnf("[rbac] schema failed: %v", err)
			return
		}
		if _, err := db.Exec(userDataSchema); err != nil {
			st.err = err
			_ = db.Close()
			warnf("[rbac] user data schema failed: %v", err)
			return
		}
		if err := s.migrateLegacyState(db); err != nil {
			warnf("[state] legacy migration failed: %v", err)
		}
		if err := s.migrateLegacyUserData(db); err != nil {
			warnf("[state] legacy user-data migration failed: %v", err)
		}
		_ = addStateColumn(db, "webhook_delivery", "payload", "TEXT NOT NULL DEFAULT ''")
		st.db = db
		s.seedRBACLocked(st.db)
		_ = s.setMetaDefault(st.db, "schema_version", "1")
		ownerID, err := s.ensureOwnerLocked(st.db)
		if err != nil {
			warnf("[rbac] bootstrap owner failed: %v", err)
		}
		if err := s.migrateDefaultUserData(st.db, ownerID); err != nil {
			warnf("[state] migrate default user data: %v", err)
		}
	})
	return s.auth
}

func (s *Server) setMetaDefault(db *sql.DB, k, v string) error {
	if db == nil {
		return nil
	}
	_, err := db.Exec(`insert into meta(k,v) values(?,?) on conflict(k) do nothing`, k, v)
	return err
}

func (s *Server) seedRBACLocked(db *sql.DB) {
	if db == nil {
		return
	}
	now := time.Now().Unix()
	for _, r := range []struct {
		id, name, desc string
		isAdmin        int
	}{
		{roleOwner, "系统所有者", "拥有全部权限，不可删除/禁用/降级", 1},
		{roleAdmin, "管理员", "管理用户、媒体库与元数据，不能修改系统设置和所有者", 1},
		{roleUser, "普通用户", "仅可浏览与播放被授权的媒体库", 0},
	} {
		_, _ = db.Exec(`insert into role(id,name,description,is_admin,is_system,created_at) values(?,?,?,?,1,?)
			on conflict(id) do update set name=excluded.name, description=excluded.description, is_admin=excluded.is_admin, is_system=1`,
			r.id, r.name, r.desc, r.isAdmin, now)
	}
	for _, p := range allPermissions {
		_, _ = db.Exec(`insert into permission(key,description) values(?,?) on conflict(key) do update set description=excluded.description`,
			p, permissionDescriptions[p])
	}
	for role, perms := range rolePermissions {
		for _, p := range perms {
			_, _ = db.Exec(`insert into role_permission(role_id,permission_key) values(?,?) on conflict do nothing`, role, p)
		}
	}
	// Owner must always have every permission.
	for _, p := range allPermissions {
		_, _ = db.Exec(`insert into role_permission(role_id,permission_key) values(?,?) on conflict do nothing`, roleOwner, p)
	}
}

func (s *Server) ensureOwnerLocked(db *sql.DB) (string, error) {
	if db == nil {
		return "", errors.New("state db unavailable")
	}
	var n int
	if err := db.QueryRow(`select count(*) from users`).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		var id string
		_ = db.QueryRow(`select id from users where is_owner=1 order by created_at,id limit 1`).Scan(&id)
		return id, nil
	}
	user := strings.TrimSpace(s.cfg.AuthUser)
	pass := s.cfg.AuthPass
	if user == "" || pass == "" {
		return "", nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcryptCost)
	if err != nil {
		return "", err
	}
	id := newOpaqueID()
	now := time.Now().Unix()
	_, err = db.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values(?,?,?,?,?,1,2,1,0,?,?)`, id, user, user, string(hash), roleOwner, now, now)
	if err != nil {
		return "", err
	}
	_, _ = db.Exec(`insert or replace into meta(k,v) values('owner_user_id',?)`, id)
	return id, nil
}

// ownerID returns the owner user id from the durable state db ("" if absent).
func (s *Server) ownerID() string {
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return ""
	}
	var id string
	_ = st.db.QueryRow(`select id from users where is_owner=1 limit 1`).Scan(&id)
	return id
}

// migrateDefaultUserData rewrites legacy user_key='default' rows in the
// state db's user-data tables to the owner id.
func (s *Server) migrateDefaultUserData(db *sql.DB, ownerID string) error {
	if db == nil || ownerID == "" {
		return nil
	}
	hasTable := func(name string) bool {
		var n int
		_ = db.QueryRow(`select count(*) from sqlite_master where type='table' and name=?`, name).Scan(&n)
		return n > 0
	}
	if hasTable("play_progress") {
		_, _ = db.Exec(`insert or ignore into play_progress(item_id,media_file_id,user_key,position_ms,duration_ms,updated_at)
			select item_id,media_file_id,?,position_ms,duration_ms,updated_at from play_progress where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from play_progress where user_key='default'`)
	}
	if hasTable("play_history") {
		_, _ = db.Exec(`insert or ignore into play_history(item_id,media_file_id,user_key,position_ms,last_event,play_count,last_played_at)
			select item_id,media_file_id,?,position_ms,last_event,play_count,last_played_at from play_history where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from play_history where user_key='default'`)
	}
	if hasTable("item_user") {
		_, _ = db.Exec(`insert or ignore into item_user(item_id,user_key,favorite,played,updated_at)
			select item_id,?,favorite,played,updated_at from item_user where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from item_user where user_key='default'`)
	}
	if hasTable("media_user") {
		_, _ = db.Exec(`insert or ignore into media_user(item_id,media_file_id,user_key,favorite,played,updated_at)
			select item_id,media_file_id,?,favorite,played,updated_at from media_user where user_key='default'`, ownerID)
		_, _ = db.Exec(`delete from media_user where user_key='default'`)
	}
	return nil
}

func (s *Server) ensureLibraryPublicIDs(db *sql.DB) error {
	if db == nil {
		return nil
	}
	var n int
	if err := db.QueryRow(`select count(*) from sqlite_master where type='table' and name='library'`).Scan(&n); err != nil || n == 0 {
		return nil
	}
	rows, err := db.Query(`pragma table_info(library)`)
	if err != nil {
		return err
	}
	has := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk) == nil && name == "public_id" {
			has = true
		}
	}
	rows.Close()
	if !has {
		if _, err := db.Exec(`alter table library add column public_id text`); err != nil {
			return err
		}
	}
	missing, err := db.Query(`select id from library where public_id is null or public_id=''`)
	if err != nil {
		return err
	}
	var ids []int64
	for missing.Next() {
		var id int64
		if missing.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	missing.Close()
	for _, id := range ids {
		_, _ = db.Exec(`update library set public_id=? where id=? and (public_id is null or public_id='')`, newOpaqueID(), id)
	}
	_, _ = db.Exec(`create unique index if not exists idx_library_public_id on library(public_id)`)
	return nil
}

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

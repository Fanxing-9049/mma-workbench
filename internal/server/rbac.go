package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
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
	ID          string          `json:"id"`
	Username    string          `json:"username"`
	DisplayName string          `json:"display_name"`
	RoleID      string          `json:"role_id"`
	RoleName    string          `json:"role_name"`
	IsOwner     bool            `json:"is_owner"`
	IsAdmin     bool            `json:"is_admin"`
	Enabled      bool            `json:"enabled"`
	MaxDevices   int             `json:"max_devices"`
	MustChangePW bool            `json:"must_change_pw"`
	Permissions map[string]bool `json:"permissions"`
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

func (s *Server) stateDBPath() string {
	if p := strings.TrimSpace(s.cfg.CatalogDB); p != "" {
		return p
	}
	if strings.TrimSpace(s.cfg.DataDir) == "" {
		return ""
	}
	return filepath.Join(s.cfg.DataDir, "mma_catalog.db")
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
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(8000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
		if err != nil {
			st.err = err
			warnf("[rbac] open state db failed: %v", err)
			return
		}
		db.SetMaxOpenConns(4)
		if _, err := db.Exec(rbacSchema); err != nil {
			st.err = err
			_ = db.Close()
			warnf("[rbac] schema failed: %v", err)
			return
		}
		_ = addStateColumn(db, "webhook_delivery", "payload", "TEXT NOT NULL DEFAULT ''")
		st.db = db
		s.seedRBACLocked(st.db)
		_ = s.ensureLibraryPublicIDs(st.db)
		_ = s.migrateDefaultUserData(st.db)
		_ = s.setMetaDefault(st.db, "schema_version", "1")
		if _, err := s.ensureOwnerLocked(st.db); err != nil {
			warnf("[rbac] bootstrap owner failed: %v", err)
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

func (s *Server) migrateDefaultUserData(db *sql.DB) error {
	if db == nil {
		return nil
	}
	ownerID, err := s.ensureOwnerLocked(db)
	if err != nil || ownerID == "" {
		return err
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

func sessionHash(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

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

func (s *Server) routePermission(r *http.Request) string {
	p := r.URL.Path
	m := r.Method
	if strings.HasPrefix(p, "/api/admin/") {
		switch {
		case p == "/api/admin/audit":
			return permLogsView
		case strings.HasPrefix(p, "/api/admin/libraries"):
			return permLibraryManage
		case strings.HasPrefix(p, "/api/admin/users"), strings.HasPrefix(p, "/api/admin/roles"):
			return permUserManage
		default:
			return permUserManage
		}
	}
	switch p {
	case "/api/login", "/api/logout", "/api/me", "/healthz":
		return ""
	case "/api/libs":
		if m == http.MethodPost {
			return permLibraryManage
		}
		return permLibraryView
	case "/api/libs/reorder":
		return permLibraryManage
	case "/api/fs/list":
		return permLibraryManage
	case "/api/catalog/rescan", "/api/catalog/watch":
		if m == http.MethodPost {
			return permLibraryScan
		}
		return permLibraryView
	case "/api/logs", "/api/notify/log", "/api/webhook/events", "/api/webhook/log":
		return permLogsView
	case "/api/webhook/test", "/api/webhook/retry":
		return permSystemSettings
	case "/api/disks":
		return permMetadataEdit
	case "/api/system-config", "/api/config", "/api/features":
		if m == http.MethodGet {
			return permLibraryView
		}
		return permSystemSettings
	case "/api/action", "/api/mdc/task", "/api/gaps/batch/restart", "/api/notify/test", "/api/notify/import-emby":
		return permMetadataEdit
	case "/api/stream", "/api/transcode", "/api/local/stream", "/api/emby/media",
		"/api/emby/play", "/api/emby/stream", "/api/lib/play":
		return permLibraryPlay
	case "/api/emby/progress":
		return permLibraryPlay
	case "/api/emby/action":
		return permLibraryView
	case "/api/catalog/items", "/api/catalog/subtitle", "/api/subtitle", "/api/favorites",
		"/api/play/history", "/api/home/continue", "/api/home/hero", "/api/home/latest",
		"/api/home/lib_latest", "/api/home/mdc_latest", "/api/emby/items", "/api/emby/detail",
		"/api/emby/image", "/api/emby/poster", "/api/emby/playlist", "/api/emby/shots",
		"/api/emby/shot", "/api/emby/actor", "/api/emby/overview",
		"/api/lib/items", "/api/lib/poster", "/api/capabilities",
		"/api/notifications", "/api/avatar", "/img", "/api/events", "/api/catalog/status",
		"/api/catalog/watch/status", "/api/stats", "/api/tasks", "/api/ids", "/api/actresses":
		return permLibraryView
	}
	if strings.HasPrefix(p, "/api/gaps/") {
		return permLibraryView
	}
	if strings.HasPrefix(p, "/api/admin/") {
		return permUserManage
	}
	if m == http.MethodGet || m == http.MethodHead {
		return permLibraryView
	}
	return permMetadataEdit
}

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
		"permissions": u.PermissionList(), "libraries": s.accessibleLibraryNames(u),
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
	oldPW := pyStr(req["old"])
	newPW := pyStr(req["new"])
	if newPW == "" {
		newPW = pyStr(req["new_password"])
	}
	if oldPW == "" || len(newPW) < 8 {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "新密码至少 8 位"})
		return
	}
	if newPW == oldPW {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "新密码不能与旧密码相同"})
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
					writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Unauthorized"})
					return
				}
				if !u.Can(permEmbyAccess) {
					s.logEmbyAccess(r, http.StatusForbidden, 0)
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "Forbidden"})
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
		case p == "/healthz", p == "/api/login", p == "/api/me", p == "/api/logout", p == "/api/webhook/inbound":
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

func (s *Server) allowedLibrariesForUser(u *AuthUser, play bool) map[string]bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return nil
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return map[string]bool{}
	}
	col := "can_view"
	if play {
		col = "can_play"
	}
	rows, err := st.db.Query(`select l.name from library l join library_access a on a.library_public_id=l.public_id
		where a.user_id=? and a.`+col+`=1 and l.enabled=1`, u.ID)
	if err != nil {
		return map[string]bool{}
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out[name] = true
		}
	}
	return out
}

func (s *Server) allowedLibraries(r *http.Request) map[string]bool {
	return s.allowedLibrariesForUser(currentAuthUser(r), false)
}

func (s *Server) allowedPlayLibraries(r *http.Request) map[string]bool {
	return s.allowedLibrariesForUser(currentAuthUser(r), true)
}

func (s *Server) canViewLibrary(u *AuthUser, lib string) bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	if lib == "" {
		return false
	}
	allowed := s.allowedLibrariesForUser(u, false)
	if allowed == nil {
		return true
	}
	return allowed[lib]
}

func (s *Server) canPlayLibrary(u *AuthUser, lib string) bool {
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	if lib == "" {
		return false
	}
	allowed := s.allowedLibrariesForUser(u, true)
	if allowed == nil {
		return true
	}
	return allowed[lib]
}

func (s *Server) accessibleLibraryNames(u *AuthUser) []string {
	if u == nil || u.IsAdmin || u.IsOwner {
		libs := s.getLibraries()
		out := make([]string, 0, len(libs))
		for _, l := range libs {
			out = append(out, l.Name)
		}
		return out
	}
	allowed := s.allowedLibrariesForUser(u, false)
	out := make([]string, 0, len(allowed))
	for name := range allowed {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func (s *Server) filteredLibraries(r *http.Request) []Library {
	all := s.getLibraries()
	u := currentAuthUser(r)
	if u == nil || u.IsAdmin || u.IsOwner {
		return all
	}
	allowed := s.allowedLibrariesForUser(u, false)
	out := make([]Library, 0, len(all))
	for _, l := range all {
		if allowed[l.Name] {
			out = append(out, l)
		}
	}
	return out
}

// itemAccessAllowed checks catalog item library ACL. For non-catalog items it
// allows admin/owner only; Emby fallback is not exposed to normal users until
// the Emby compatibility layer maps its ACL.
func (s *Server) itemAccessAllowed(r *http.Request, pub string, play bool) bool {
	u := currentAuthUser(r)
	if u == nil || u.IsAdmin || u.IsOwner {
		return true
	}
	it := s.catItemByPublic(pub)
	if it == nil {
		return false
	}
	lib := mapStr(it, "lib")
	if play {
		return s.canPlayLibrary(u, lib)
	}
	return s.canViewLibrary(u, lib)
}

func (s *Server) denyItemAccess(w http.ResponseWriter, r *http.Request, pub string, play bool) bool {
	if s.itemAccessAllowed(r, pub, play) {
		return false
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
	return true
}

func (s *Server) libraryOfHostPath(hp string) string {
	c := s.catUsable()
	if c == nil || hp == "" {
		return ""
	}
	rows := c.queryMaps(`select l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
		where mf.host_path=? limit 1`, hp)
	if len(rows) > 0 {
		return mapStr(rows[0], "lib")
	}
	return ""
}

func (s *Server) libraryOfStrmURL(u string) string {
	if u == "" {
		return ""
	}
	return s.strmURLIndex()[u]
}

// strmURLIndex maps every .strm URL in enabled libraries to its library name.
// URLs are stored in media_file.strm_url during catalog scans, so the index is
// built from SQL instead of reading thousands of .strm files from disk.
func (s *Server) strmURLIndex() map[string]string {
	now := time.Now()
	s.strmIdxMu.Lock()
	if s.strmIdx != nil && now.Sub(s.strmIdxAt) < 60*time.Second {
		m := s.strmIdx
		s.strmIdxMu.Unlock()
		return m
	}
	s.strmIdxMu.Unlock()
	c := s.catUsable()
	if c == nil {
		return nil
	}
	rows := c.queryMaps(`select mf.strm_url as u, l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
		where l.enabled=1 and i.deleted_at=0 and coalesce(mf.strm_url,'')<>''`)
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		if v := mapStr(r, "u"); v != "" {
			if _, ok := m[v]; !ok {
				m[v] = mapStr(r, "lib")
			}
		}
	}
	if len(m) == 0 {
		// Legacy databases not yet backfilled: read the .strm files once and
		// persist the URLs in the background so later calls are SQL-only.
		legacy := c.queryMaps(`select mf.host_path, l.name as lib from media_file mf join item i on i.id=mf.item_id join library l on l.id=i.library_id
			where l.enabled=1 and mf.host_path like '%.strm'`)
		for _, r := range legacy {
			if v := readStrm(mapStr(r, "host_path")); v != "" {
				if _, ok := m[v]; !ok {
					m[v] = mapStr(r, "lib")
				}
			}
		}
		go s.backfillStrmURLs()
	} else {
		var missing int
		_ = c.db.QueryRow(`select count(*) from media_file where kind='strm' and coalesce(strm_url,'')=''`).Scan(&missing)
		if missing > 0 {
			go s.backfillStrmURLs()
		}
	}
	s.strmIdxMu.Lock()
	s.strmIdx = m
	s.strmIdxAt = now
	s.strmIdxMu.Unlock()
	return m
}

// backfillStrmURLs fills media_file.strm_url for rows created before the
// column existed. Runs at most once per process.
func (s *Server) backfillStrmURLs() {
	s.strmIdxMu.Lock()
	if s.strmBackfilling {
		s.strmIdxMu.Unlock()
		return
	}
	s.strmBackfilling = true
	s.strmIdxMu.Unlock()
	defer func() {
		s.strmIdxMu.Lock()
		s.strmBackfilling = false
		s.strmIdxMu.Unlock()
	}()
	c := s.catUsable()
	if c == nil || c.db == nil {
		return
	}
	start := time.Now()
	rows := c.queryMaps(`select id, host_path from media_file where kind='strm' and coalesce(strm_url,'')=''`)
	if len(rows) == 0 {
		return
	}
	filled, failed := 0, 0
	const batchSize = 500
	for startIdx := 0; startIdx < len(rows); startIdx += batchSize {
		end := startIdx + batchSize
		if end > len(rows) {
			end = len(rows)
		}
		tx, err := c.db.Begin()
		if err != nil {
			log.Printf("[catalog] strm backfill begin: %v", err)
			return
		}
		updates := 0
		for _, r := range rows[startIdx:end] {
			u := readStrm(mapStr(r, "host_path"))
			if u == "" {
				failed++
				continue
			}
			if _, e := tx.Exec(`update media_file set strm_url=? where id=?`, u, mapInt64Must(r, "id")); e != nil {
				failed++
				continue
			}
			updates++
			filled++
		}
		if updates == 0 {
			_ = tx.Rollback()
			continue
		}
		if e := tx.Commit(); e != nil {
			log.Printf("[catalog] strm backfill commit: %v", e)
			return
		}
	}
	s.strmIdxMu.Lock()
	s.strmIdxAt = time.Time{}
	s.strmIdxMu.Unlock()
	log.Printf("[catalog] strm backfill: %d filled, %d skipped in %s", filled, failed, time.Since(start).Round(time.Millisecond))
}

// folderStrmURLAllowed checks cached folder-library scan entries for a .strm
// file whose URL equals u. The URL set is cached so requests never read files.
func (s *Server) folderStrmURLAllowed(u string) bool {
	s.folderStrmMu.Lock()
	defer s.folderStrmMu.Unlock()
	if s.folderStrmSet == nil || time.Since(s.folderStrmAt) > 60*time.Second {
		s.libScanMu.Lock()
		var paths []string
		for _, e := range s.libScan {
			for _, it := range e.items {
				if strings.HasSuffix(strings.ToLower(it.Path), ".strm") {
					paths = append(paths, it.Path)
				}
			}
		}
		s.libScanMu.Unlock()
		set := make(map[string]bool, len(paths))
		for _, p := range paths {
			if v := readStrm(p); v != "" {
				set[v] = true
			}
		}
		s.folderStrmSet = set
		s.folderStrmAt = time.Now()
	}
	return s.folderStrmSet[u]
}

func (s *Server) denyLibraryAccess(w http.ResponseWriter, r *http.Request, lib string, play bool) bool {
	u := currentAuthUser(r)
	if u == nil || u.IsAdmin || u.IsOwner {
		return false
	}
	ok := s.canViewLibrary(u, lib)
	if play {
		ok = s.canPlayLibrary(u, lib)
	}
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "forbidden"})
		return true
	}
	return false
}

// appendAllowedLibFilter appends an ACL filter on library name to a query.
// nil means "all libraries" (owner/admin or auth disabled); an empty map means
// "no libraries".
func appendAllowedLibFilter(where []string, args []any, col string, allowed map[string]bool) ([]string, []any) {
	if allowed == nil {
		return where, args
	}
	if len(allowed) == 0 {
		return append(where, "1=0"), args
	}
	names := make([]string, 0, len(allowed))
	for n := range allowed {
		names = append(names, n)
	}
	sort.Strings(names)
	ph := make([]string, len(names))
	for i, n := range names {
		ph[i] = "?"
		args = append(args, n)
	}
	where = append(where, col+" in ("+strings.Join(ph, ",")+")")
	return where, args
}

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
		writeJSON(w, 404, map[string]any{"error": "not found"})
	}
}

func adminUserMap(db *sql.DB, u *AuthUser) map[string]any {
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
		rows, err := db.Query(`select a.library_public_id,a.can_view,a.can_play,coalesce(l.name,'') as name
			from library_access a left join library l on l.public_id=a.library_public_id where a.user_id=?`, u.ID)
		if err == nil {
			for rows.Next() {
				var pid, name string
				var cv, cp int
				if rows.Scan(&pid, &cv, &cp, &name) == nil {
					libs = append(libs, map[string]any{"library_public_id": pid, "name": name, "can_view": cv != 0, "can_play": cp != 0})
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
				writeJSON(w, 500, map[string]any{"error": err.Error()})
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
					out = append(out, adminUserMap(st.db, u))
				}
			}
			writeJSON(w, 200, map[string]any{"ok": true, "users": out})
			return
		case http.MethodPost:
			s.adminCreateUser(w, r, st, actor)
			return
		default:
			writeJSON(w, 405, map[string]any{"error": "method not allowed"})
			return
		}
	}
	target, err := s.userByID(st.db, id)
	if err != nil || target == nil {
		writeJSON(w, 404, map[string]any{"error": "user not found"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, map[string]any{"ok": true, "user": adminUserMap(st.db, target)})
	case http.MethodPatch, http.MethodPost:
		s.adminUpdateUser(w, r, st, actor, target)
	case http.MethodDelete:
		s.adminDeleteUser(w, r, st, actor, target)
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

func resolveRoleID(db *sql.DB, v any) string {
	raw := strings.TrimSpace(pyStr(v))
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
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	username := strings.TrimSpace(pyStr(req["username"]))
	pw := pyStr(req["password"])
	if username == "" || pw == "" {
		writeJSON(w, 400, map[string]any{"error": "username and password required"})
		return
	}
	roleID := resolveRoleID(st.db, firstAny(req["role_id"], req["role"]))
	if roleID == roleOwner {
		writeJSON(w, 400, map[string]any{"error": "cannot create another owner"})
		return
	}
	if !actor.IsOwner && roleID != roleUser {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin can only create regular users"})
		return
	}
	var roleCount int
	_ = st.db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&roleCount)
	if roleCount == 0 {
		writeJSON(w, 400, map[string]any{"error": "unknown role"})
		return
	}
	display := strings.TrimSpace(pyStr(req["display_name"]))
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
		writeJSON(w, 500, map[string]any{"error": "hash failed"})
		return
	}
	id := newOpaqueID()
	now := time.Now().Unix()
	_, err = st.db.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values(?,?,?,?,?,?,?,0,?,?,?)`, id, username, display, string(hash), roleID, enabled, maxDevices, pyTruthy(req["must_change_pw"]), now, now)
	if err != nil {
		writeJSON(w, 409, map[string]any{"error": err.Error()})
		return
	}
	nu, _ := s.userByID(st.db, id)
	s.audit(r, actor, "user_create", "user", id, username+" role="+roleID)
	writeJSON(w, 200, map[string]any{"ok": true, "user": adminUserMap(st.db, nu)})
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, target *AuthUser) {
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot modify owner"})
		return
	}
	display := target.DisplayName
	if v, ok := req["display_name"]; ok {
		display = strings.TrimSpace(pyStr(v))
	}
	roleID := target.RoleID
	if v, ok := req["role_id"]; ok {
		roleID = resolveRoleID(st.db, v)
	} else if v, ok := req["role"]; ok {
		roleID = resolveRoleID(st.db, v)
	}
	if target.IsOwner && roleID != roleOwner {
		writeJSON(w, 400, map[string]any{"error": "owner cannot be demoted"})
		return
	}
	if !target.IsOwner && roleID == roleOwner {
		writeJSON(w, 400, map[string]any{"error": "cannot promote to owner"})
		return
	}
	if !actor.IsOwner && (target.RoleID == roleAdmin || roleID != roleUser) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin can only modify regular users"})
		return
	}
	var roleCount int
	_ = st.db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&roleCount)
	if roleCount == 0 {
		writeJSON(w, 400, map[string]any{"error": "unknown role"})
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
		writeJSON(w, 400, map[string]any{"error": "owner cannot be disabled"})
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
		writeJSON(w, 500, map[string]any{"error": err.Error()})
		return
	}
	if pw := pyStr(req["password"]); pw != "" {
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
	writeJSON(w, 200, map[string]any{"ok": true, "user": adminUserMap(st.db, nu)})
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser, target *AuthUser) {
	if target.IsOwner && !actor.IsOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot modify owner"})
		return
	}
	if target.IsOwner {
		writeJSON(w, 400, map[string]any{"error": "owner cannot be deleted"})
		return
	}
	if !actor.IsOwner && target.RoleID == roleAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin cannot delete another admin"})
		return
	}
	if actor.ID == target.ID {
		writeJSON(w, 400, map[string]any{"error": "cannot delete current user"})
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
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	target, err := s.userByID(st.db, id)
	if err != nil || target == nil {
		writeJSON(w, 404, map[string]any{"error": "user not found"})
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot modify owner"})
		return
	}
	if !actor.IsOwner && target.RoleID == roleAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin cannot modify another admin"})
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	pw := pyStr(req["password"])
	if pw == "" {
		writeJSON(w, 400, map[string]any{"error": "password required"})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "hash failed"})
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
		writeJSON(w, 404, map[string]any{"error": "user not found"})
		return
	}
	if target.IsOwner && !actor.IsOwner {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cannot modify owner"})
		return
	}
	if !actor.IsOwner && target.RoleID == roleAdmin {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "admin cannot modify another admin"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := st.db.Query(`select l.public_id,l.name,coalesce(a.can_view,0),coalesce(a.can_play,0)
			from library l left join library_access a on a.library_public_id=l.public_id and a.user_id=? order by l.id`, id)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": true, "libraries": []any{}})
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var pid, name string
			var cv, cp int
			if rows.Scan(&pid, &name, &cv, &cp) == nil {
				out = append(out, map[string]any{"library_public_id": pid, "name": name, "can_view": cv != 0, "can_play": cp != 0})
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "user_id": id, "libraries": out})
	case http.MethodPut, http.MethodPost:
		body, tooBig := readBody(r, 65536)
		if tooBig {
			writeJSON(w, 413, map[string]any{"error": "too large"})
			return
		}
		req, ok := parseJSONBody(body)
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "bad request"})
			return
		}
		raw, _ := req["libraries"].([]any)
		now := time.Now().Unix()
		tx, err := st.db.Begin()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		defer tx.Rollback()
		if _, err := tx.Exec(`delete from library_access where user_id=?`, id); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		for _, x := range raw {
			m := asMap(x)
			if m == nil {
				continue
			}
			pid := strings.TrimSpace(pyStr(firstAny(m["library_public_id"], m["public_id"], m["id"])))
			name := strings.TrimSpace(pyStr(m["name"]))
			if pid == "" && name != "" {
				_ = tx.QueryRow(`select public_id from library where name=?`, name).Scan(&pid)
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
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		s.audit(r, actor, "library_access_update", "user", id, fmt.Sprintf("%d entries", len(raw)))
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

func (s *Server) adminRoles(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	rows, err := st.db.Query(`select id,name,description,is_admin,is_system from role order by case id when 'owner' then 0 when 'admin' then 1 else 2 end, id`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": err.Error()})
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
			writeJSON(w, 500, map[string]any{"error": err.Error()})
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
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "only owner can change role permissions"})
			return
		}
		if roleID == roleOwner {
			writeJSON(w, 400, map[string]any{"error": "owner permissions are fixed"})
			return
		}
		var n int
		_ = st.db.QueryRow(`select count(*) from role where id=?`, roleID).Scan(&n)
		if n == 0 {
			writeJSON(w, 404, map[string]any{"error": "role not found"})
			return
		}
		body, tooBig := readBody(r, 16384)
		if tooBig {
			writeJSON(w, 413, map[string]any{"error": "too large"})
			return
		}
		req, ok := parseJSONBody(body)
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "bad request"})
			return
		}
		raw, _ := req["permissions"].([]any)
		valid := map[string]bool{}
		for _, p := range allPermissions {
			valid[p] = true
		}
		perms := map[string]bool{}
		for _, x := range raw {
			p := strings.TrimSpace(pyStr(x))
			if p == "" {
				continue
			}
			if !valid[p] {
				writeJSON(w, 400, map[string]any{"error": "unknown permission: " + p})
				return
			}
			perms[p] = true
		}
		if roleID == roleAdmin {
			delete(perms, permSystemSettings)
		}
		tx, err := st.db.Begin()
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		defer tx.Rollback()
		_, _ = tx.Exec(`delete from role_permission where role_id=?`, roleID)
		for p := range perms {
			_, _ = tx.Exec(`insert into role_permission(role_id,permission_key) values(?,?)`, roleID, p)
		}
		if err := tx.Commit(); err != nil {
			writeJSON(w, 500, map[string]any{"error": err.Error()})
			return
		}
		s.audit(r, actor, "role_permissions_update", "role", roleID, fmt.Sprintf("%d permissions", len(perms)))
		writeJSON(w, 200, map[string]any{"ok": true, "role_id": roleID, "permissions": perms})
	default:
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
	}
}

func (s *Server) adminLibraries(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	rows, err := st.db.Query(`select l.public_id,l.name,l.source,l.root_path,l.enabled,
		(select count(*) from item i where i.library_id=l.id and i.deleted_at=0) as items
		from library l order by l.id`)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": true, "libraries": []any{}})
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var pid, name, source, root string
		var enabled int
		var items int64
		if rows.Scan(&pid, &name, &source, &root, &enabled, &items) == nil {
			out = append(out, map[string]any{"public_id": pid, "name": name, "source": source, "root_path": root, "enabled": enabled != 0, "items": items})
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "libraries": out})
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request, st *authStore, actor *AuthUser) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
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

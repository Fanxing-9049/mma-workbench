package rbac

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"mma/internal/store"
)

// BcryptCost is the cost factor used for all pw hashes.
const BcryptCost = 12

// Built-in role ids.
const (
	RoleOwner = "owner"
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Permission keys.
const (
	PermLibraryView    = "library.view"
	PermLibraryPlay    = "library.play"
	PermLibraryManage  = "library.manage"
	PermLibraryScan    = "library.scan"
	PermMetadataEdit   = "metadata.edit"
	PermUserManage     = "user.manage"
	PermSystemSettings = "system.settings"
	PermLogsView       = "logs.view"
	PermEmbyAccess     = "emby.access"
)

// SessionTTL is the lifetime of a login session.
const SessionTTL = 30 * 24 * time.Hour

// AllPermissions lists every permission key.
var AllPermissions = []string{
	PermLibraryView, PermLibraryPlay, PermLibraryManage, PermLibraryScan,
	PermMetadataEdit, PermUserManage, PermSystemSettings, PermLogsView, PermEmbyAccess,
}

// PermissionDescriptions maps permission keys to Chinese UI labels.
var PermissionDescriptions = map[string]string{
	PermLibraryView:    "查看媒体库与条目",
	PermLibraryPlay:    "播放媒体库内容",
	PermLibraryManage:  "新增/删除/排序媒体库",
	PermLibraryScan:    "触发目录扫描与监听开关",
	PermMetadataEdit:   "编辑元数据/合集/缺口/MDC 任务",
	PermUserManage:     "管理用户、角色与媒体库授权",
	PermSystemSettings: "修改系统设置与配置",
	PermLogsView:       "查看运行日志与审计日志",
	PermEmbyAccess:     "使用 Emby 兼容访问入口",
}

// RolePermissions are the default permission sets per built-in role.
var RolePermissions = map[string][]string{
	RoleOwner: AllPermissions,
	RoleAdmin: {
		PermLibraryView, PermLibraryPlay, PermLibraryManage, PermLibraryScan,
		PermMetadataEdit, PermUserManage, PermLogsView, PermEmbyAccess,
	},
	RoleUser: {
		PermLibraryView, PermLibraryPlay, PermEmbyAccess,
	},
}

// Schema is the state database DDL for RBAC, sessions, audit and webhook log.
const Schema = `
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

// User is a resolved account with its effective permissions.
type User struct {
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

// Can reports whether the user holds perm (nil user means auth disabled).
func (u *User) Can(perm string) bool {
	if u == nil {
		return true
	}
	if u.IsOwner {
		return true
	}
	return u.Permissions[perm]
}

// PermissionList returns the sorted list of granted permissions.
func (u *User) PermissionList() []string {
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

// NewID returns a 32-char random hex identifier.
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// Seed inserts built-in roles, permissions and role-permission defaults.
func Seed(db *sql.DB) {
	if db == nil {
		return
	}
	now := time.Now().Unix()
	for _, r := range []struct {
		id, name, desc string
		isAdmin        int
	}{
		{RoleOwner, "系统所有者", "拥有全部权限，不可删除/禁用/降级", 1},
		{RoleAdmin, "管理员", "管理用户、媒体库与元数据，不能修改系统设置和所有者", 1},
		{RoleUser, "普通用户", "仅可浏览与播放被授权的媒体库", 0},
	} {
		_, _ = db.Exec(`insert into role(id,name,description,is_admin,is_system,created_at) values(?,?,?,?,1,?)
			on conflict(id) do update set name=excluded.name, description=excluded.description, is_admin=excluded.is_admin, is_system=1`,
			r.id, r.name, r.desc, r.isAdmin, now)
	}
	for _, p := range AllPermissions {
		_, _ = db.Exec(`insert into permission(key,description) values(?,?) on conflict(key) do update set description=excluded.description`,
			p, PermissionDescriptions[p])
	}
	for role, perms := range RolePermissions {
		for _, p := range perms {
			_, _ = db.Exec(`insert into role_permission(role_id,permission_key) values(?,?) on conflict do nothing`, role, p)
		}
	}
	for _, p := range AllPermissions {
		_, _ = db.Exec(`insert into role_permission(role_id,permission_key) values(?,?) on conflict do nothing`, RoleOwner, p)
	}
}

// EnsureOwner creates the initial owner account when the users table is empty.
func EnsureOwner(db *sql.DB, username, pw string) (string, error) {
	if db == nil {
		return "", sql.ErrConnDone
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
	user := strings.TrimSpace(username)
	if user == "" || pw == "" {
		return "", nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pw), BcryptCost)
	if err != nil {
		return "", err
	}
	id := NewID()
	now := time.Now().Unix()
	_, err = db.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values(?,?,?,?,?,1,2,1,0,?,?)`, id, user, user, string(hash), RoleOwner, now, now)
	if err != nil {
		return "", err
	}
	_, _ = db.Exec(`insert or replace into meta(k,v) values('owner_user_id',?)`, id)
	return id, nil
}

// UserByID loads one user with permissions.
func UserByID(db *sql.DB, id string) (*User, error) {
	if db == nil || id == "" {
		return nil, sql.ErrNoRows
	}
	row := db.QueryRow(`select u.id,u.username,u.display_name,u.role_id,r.name,r.is_admin,u.enabled,u.max_devices,u.is_owner,u.must_change_pw
		from users u left join role r on r.id=u.role_id where u.id=?`, id)
	return ScanUser(db, row)
}

// UserByUsername loads one user plus its pw hash.
func UserByUsername(db *sql.DB, name string) (*User, string, error) {
	if db == nil || strings.TrimSpace(name) == "" {
		return nil, "", sql.ErrNoRows
	}
	row := db.QueryRow(`select u.id,u.username,u.display_name,u.role_id,r.name,r.is_admin,u.enabled,u.max_devices,u.is_owner,u.must_change_pw,u.pw_hash
		from users u left join role r on r.id=u.role_id where u.username=? collate nocase`, strings.TrimSpace(name))
	var hash string
	u, err := scanUserWithExtra(db, row, &hash)
	return u, hash, err
}

// ScanUser decodes one user row (same column order as UserByID).
func ScanUser(db *sql.DB, row *sql.Row) (*User, error) {
	return scanUserWithExtra(db, row, nil)
}

func scanUserWithExtra(db *sql.DB, row *sql.Row, hash *string) (*User, error) {
	var u User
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
		for _, p := range AllPermissions {
			u.Permissions[p] = true
		}
	}
	return &u, nil
}

// ResolveRoleID maps a role id/name (or legacy role alias) to a role id.
func ResolveRoleID(db *sql.DB, v any) string {
	raw := strings.TrimSpace(store.PyStr(v))
	if raw == "" {
		return RoleUser
	}
	switch raw {
	case RoleOwner, RoleAdmin, RoleUser:
		return raw
	}
	var id string
	_ = db.QueryRow(`select id from role where id=? or name=? limit 1`, raw, raw).Scan(&id)
	if id != "" {
		return id
	}
	return raw
}

// RoleExists reports whether role id exists.
func RoleExists(db *sql.DB, id string) bool {
	var n int
	_ = db.QueryRow(`select count(*) from role where id=?`, id).Scan(&n)
	return n > 0
}

// ListUserIDs returns user ids ordered owner-first then by creation.
func ListUserIDs(db *sql.DB) []string {
	rows, err := db.Query(`select u.id from users u order by u.is_owner desc, u.created_at, u.username`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var x string
		if rows.Scan(&x) == nil {
			ids = append(ids, x)
		}
	}
	return ids
}

// CreateUser inserts a new account.
func CreateUser(db *sql.DB, id, username, display, hash, roleID string, enabled bool, maxDevices int, mustChange bool, now int64) error {
	en := 0
	if enabled {
		en = 1
	}
	_, err := db.Exec(`insert into users(id,username,display_name,pw_hash,role_id,enabled,max_devices,is_owner,must_change_pw,created_at,updated_at)
		values(?,?,?,?,?,?,?,0,?,?,?)`, id, username, display, hash, roleID, en, maxDevices, mustChange, now, now)
	return err
}

// UpdateUser updates profile/role/flags of an existing account.
func UpdateUser(db *sql.DB, id, display, roleID string, enabled bool, maxDevices int, mustChange bool, now int64) error {
	en := 0
	if enabled {
		en = 1
	}
	must := 0
	if mustChange {
		must = 1
	}
	_, err := db.Exec(`update users set display_name=?,role_id=?,enabled=?,max_devices=?,must_change_pw=?,updated_at=? where id=?`,
		display, roleID, en, maxDevices, must, now, id)
	return err
}

// RevokeSessions invalidates all active sessions of a user.
func RevokeSessions(db *sql.DB, userID string, now int64) {
	_, _ = db.Exec(`update session_token set revoked_at=? where user_id=? and revoked_at=0`, now, userID)
}

// SetPasswordHash replaces the pw hash without touching must_change_pw.
func SetPasswordHash(db *sql.DB, id, hash string, now int64) {
	_, _ = db.Exec(`update users set pw_hash=?, updated_at=? where id=?`, hash, now, id)
}

// SetPassword stores a new pw hash, optionally forcing a change and
// always revoking existing sessions.
func SetPassword(db *sql.DB, id, hash string, mustChange bool, now int64) {
	must := 0
	if mustChange {
		must = 1
	}
	_, _ = db.Exec(`update users set pw_hash=?,must_change_pw=?,updated_at=? where id=?`, hash, must, now, id)
	RevokeSessions(db, id, now)
}

// DeleteUser removes an account and all of its per-user data.
func DeleteUser(db *sql.DB, id string) {
	_, _ = db.Exec(`delete from library_access where user_id=?`, id)
	_, _ = db.Exec(`delete from session_token where user_id=?`, id)
	_, _ = db.Exec(`delete from users where id=?`, id)
	_, _ = db.Exec(`delete from play_progress where user_key=?`, id)
	_, _ = db.Exec(`delete from play_history where user_key=?`, id)
	_, _ = db.Exec(`delete from item_user where user_key=?`, id)
	_, _ = db.Exec(`delete from media_user where user_key=?`, id)
}

// UserLibraries returns the per-library access flags keyed by library public id.
func UserLibraries(db *sql.DB, userID string) map[string][2]bool {
	out := map[string][2]bool{}
	rows, err := db.Query(`select library_public_id,can_view,can_play from library_access where user_id=?`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var pid string
		var cv, cp int
		if rows.Scan(&pid, &cv, &cp) == nil {
			out[pid] = [2]bool{cv != 0, cp != 0}
		}
	}
	return out
}

// LibraryGrant is one library permission entry to persist.
type LibraryGrant struct {
	PublicID string
	CanView  bool
	CanPlay  bool
}

// SetLibraries replaces the full library grant list for a user in one transaction.
func SetLibraries(db *sql.DB, userID string, grants []LibraryGrant, now int64) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`delete from library_access where user_id=?`, userID); err != nil {
		return err
	}
	for _, g := range grants {
		cv, cp := 0, 0
		if g.CanView || g.CanPlay {
			cv = 1
		}
		if g.CanPlay {
			cp = 1
		}
		_, _ = tx.Exec(`insert into library_access(user_id,library_public_id,can_view,can_play,created_at)
			values(?,?,?,?,?) on conflict(user_id,library_public_id) do update set can_view=excluded.can_view,can_play=excluded.can_play`,
			userID, g.PublicID, cv, cp, now)
	}
	return tx.Commit()
}

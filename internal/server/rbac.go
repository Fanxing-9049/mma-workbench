package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"time"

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

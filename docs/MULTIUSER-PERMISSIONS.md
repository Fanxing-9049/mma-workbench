# MMA 多用户与权限设计（Step 0）

## 状态

- 阶段：多用户/权限改造 Step 0（设计定稿）
- 分支：`refactor/v2`
- 版本线：仍为 `1.01.15` demo，不改现有 `v1.01.15` 标签，不发 Release
- 本阶段只落设计文档，不修改业务代码和数据库

## 目标

1. 支持多用户登录。
2. 区分系统所有者、管理员、普通用户。
3. 支持角色权限分配。
4. 支持媒体库级观影权限：可见、可播。
5. 为后续 Emby 兼容提供统一的用户、令牌和媒体库 ACL。
6. 保持现有 `/api/*` 兼容，迁移现有 `default` 用户数据。

## 非目标（本阶段不做）

- 不切换 PostgreSQL，不照搬 go-emby 的完整 schema。
- 不重构 catalog 的 `item = 一季/一部` 粒度。
- 不先做 `series_key`、`media_probe`、列表查询优化。
- 不做自定义角色管理 UI（表结构先支持）。
- 不做内容分级、影片级限制、设备强制踢出。
- 不做 Emby 协议端点；等权限体系完成后再接。

## 核心决策

- 数据库继续使用 SQLite。
- 第一阶段单库落地，不拆 `mma_state.db`；通过“重建 catalog 保留用户/权限”的操作避免误删持久数据。
- 权限模型采用 RBAC + 媒体库 ACL。
- 内置角色：`owner`、`admin`、`user`。
- 观影权限第一版只做媒体库级 `can_view` / `can_play`。
- 现有 `play_progress`、`play_history`、`item_user`、`media_user` 继续使用 `user_key` 列，语义改为 `users.id`。

---

## 一、角色与权限矩阵

### 内置角色

| 角色 | 说明 |
| --- | --- |
| `owner` | 系统所有者，初始管理员，全部权限；至少保留一个，不能删除/降级最后一个 |
| `admin` | 管理员，管理媒体库、普通用户、扫描、元数据、日志；不能修改 owner，不能改系统级设置 |
| `user` | 普通用户，只能查看和播放被授权的媒体库 |

### 权限键

| 权限 | 说明 | owner | admin | user |
| --- | --- | --- | --- | --- |
| `library.view` | 查看媒体库、条目、搜索 | ✓ | ✓ | ✓ |
| `library.play` | 播放、获取播放地址、上报进度 | ✓ | ✓ | ✓ |
| `library.manage` | 新增/编辑/删除媒体库 | ✓ | ✓ | - |
| `library.scan` | 触发扫描、重建索引 | ✓ | ✓ | - |
| `metadata.edit` | 编辑元数据、海报、NFO | ✓ | ✓ | - |
| `user.manage` | 管理普通用户和管理员 | ✓ | ✓ | - |
| `system.settings` | 系统设置、集成配置、认证配置 | ✓ | - | - |
| `logs.view` | 查看运行日志和审计日志 | ✓ | ✓ | - |
| `emby.access` | 允许通过 Emby 协议登录和访问 | ✓ | ✓ | ✓ |

### 约束

- `admin` 不能创建、修改、删除 `owner`。
- `admin` 不能把用户提升为 `owner`。
- 最后一个 `owner` 不能被禁用、降级或删除。
- 普通用户没有任何后台权限。
- 前端隐藏按钮只用于体验；所有权限必须在后端强制检查。
- `admin` 默认绕过媒体库 ACL；`owner` 同样绕过。
- 普通用户没有授权任何媒体库时，首页、搜索、详情均为空。

---

## 二、媒体库与观影权限

### 判定规则

查看：

```text
角色有 library.view
且 library_access.can_view = 1
```

播放：

```text
角色有 library.play
且 library_access.can_view = 1
且 library_access.can_play = 1
```

`owner` / `admin` 直接放行媒体库 ACL，但仍需具备对应动作权限。

### 分配规则

- 新建普通用户时默认不授权任何媒体库，由管理员显式分配。
- 新添加的媒体库不会自动授权给普通用户。
- 普通用户被禁用后，现有会话立即失效。
- 删除媒体库时清理对应 `library_access`。
- 后续内容级限制（分级/类型/影片）再增加 `content_rule`，不在第一版实现。

---

## 三、数据库设计

### 现有表调整

```sql
-- library 增加稳定 public_id，ACL 不依赖自增 ID
ALTER TABLE library ADD COLUMN public_id TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_cat_library_public_id ON library(public_id);

-- meta 增加：
-- schema_version = 1
-- server_id = 随机稳定 ID
-- emby_cursor_secret = 随机密钥（后续兼容层使用）
```

现有 `library` 行迁移时回填 UUID；新库创建时直接写入 `public_id`。

### 新增表

```sql
CREATE TABLE IF NOT EXISTS users(
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL COLLATE NOCASE UNIQUE,
  display_name TEXT,
  pw_hash TEXT NOT NULL,
  role_id TEXT NOT NULL REFERENCES role(id),
  enabled INTEGER NOT NULL DEFAULT 1,
  max_devices INTEGER NOT NULL DEFAULT 2,
  is_owner INTEGER NOT NULL DEFAULT 0,
  must_change_pw INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  last_login_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS role(
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  description TEXT,
  is_admin INTEGER NOT NULL DEFAULT 0,
  is_system INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS permission(
  key TEXT PRIMARY KEY,
  description TEXT
);

CREATE TABLE IF NOT EXISTS role_permission(
  role_id TEXT NOT NULL REFERENCES role(id) ON DELETE CASCADE,
  permission_key TEXT NOT NULL REFERENCES permission(key) ON DELETE CASCADE,
  PRIMARY KEY(role_id, permission_key)
);

CREATE TABLE IF NOT EXISTS library_access(
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  library_public_id TEXT NOT NULL,
  can_view INTEGER NOT NULL DEFAULT 0,
  can_play INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  PRIMARY KEY(user_id, library_public_id)
);
CREATE INDEX IF NOT EXISTS idx_library_access_lib ON library_access(library_public_id);

CREATE TABLE IF NOT EXISTS session_token(
  token_hash TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  kind TEXT NOT NULL DEFAULT 'web',      -- web / emby
  device_id TEXT,
  device_name TEXT,
  client TEXT,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_session_user ON session_token(user_id);
CREATE INDEX IF NOT EXISTS idx_session_expires ON session_token(expires_at);

CREATE TABLE IF NOT EXISTS audit_log(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id TEXT,
  action TEXT NOT NULL,
  target_type TEXT,
  target_id TEXT,
  detail TEXT,
  ip TEXT,
  user_agent TEXT,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_log(created_at DESC);
```

### 播放状态表

继续使用：

```text
play_progress(item_id, media_file_id, user_key, ...)
play_history(item_id, media_file_id, user_key, ...)
item_user(item_id, user_key, ...)
media_user(item_id, media_file_id, user_key, ...)
```

`user_key` 存 `users.id`；不重命名列，减少现有 SQL 改动。

---

## 四、认证与会话

- 密码算法：bcrypt cost 12；需要新增 `golang.org/x/crypto/bcrypt` 依赖。
- 令牌：32 字节随机数，数据库只存 SHA-256 哈希。
- Web 会话：HttpOnly cookie，默认 30 天；可退出、可撤销。
- Emby 令牌：复用 `session_token`，`kind='emby'`；后续兼容层直接读取。
- 登录限速：按 IP、用户名限制失败次数；失败写审计日志。
- 首次启动：
  - `users` 表为空时，用配置 `auth.user` / `auth.pass` 创建 `owner`。
  - 之后配置文件只作为恢复入口，日常账号从数据库管理。
- 升级后旧 `mma_sessions.json` 会话统一失效，需要重新登录。
- `must_change_pw` 用于首次登录强制改密，第一版可先支持字段，不强制弹窗。

---

## 五、迁移顺序

1. 备份 `mma_catalog.db`。
2. 写 `meta.schema_version`，执行幂等迁移。
3. 创建 `role`、`permission`、`role_permission`，写入内置角色权限。
4. 给现有 `library` 回填 `public_id`。
5. 用配置账号创建 owner；配置账号不存在时使用当前 `auth.user`。
6. 把 `user_key='default'` 的进度、历史、收藏迁移到 owner 的 `users.id`。
7. 旧 `mma_sessions.json` 清空或停用。
8. 在临时库跑测试，确认旧数据未丢失、旧 `/api` 行为不变。

迁移必须幂等：重复启动不能重复创建角色、owner 或重复迁移数据。

---

## 六、后台接口

```text
GET    /api/admin/users
POST   /api/admin/users
PATCH  /api/admin/users/{id}
DELETE /api/admin/users/{id}
POST   /api/admin/users/{id}/reset-pw

GET    /api/admin/roles
PUT    /api/admin/roles/{id}/permissions

GET    /api/admin/users/{id}/libraries
PUT    /api/admin/users/{id}/libraries

GET    /api/admin/audit
```

`/api/me` 返回：

```json
{
  "user": {...},
  "role": {...},
  "permissions": [...],
  "libraries": [...]
}
```

---

## 七、权限落点

所有接口必须走统一权限检查，重点包括：

```text
/api/local/stream?p=...
/api/emby/media
/api/stream
/api/transcode
/api/emby/*
图片、字幕、搜索、日志、扫描、后台接口
```

`/api/local/stream?p=` 不能只按路径放行；必须先解析到 `media_file` 和所属媒体库，再检查 `can_view` / `can_play`。

后台接口按权限键检查：

```text
user.manage
library.manage
library.scan
metadata.edit
system.settings
logs.view
```

---

## 八、验收清单

- [ ] owner 能创建 admin 和普通用户。
- [ ] admin 能管理普通用户，但不能修改 owner。
- [ ] 普通用户只能看到被授权的媒体库。
- [ ] 普通用户直接访问未授权条目的详情、海报、字幕、流地址返回 403。
- [ ] 普通用户没有 `library.play` 或库 `can_play=0` 时不能播放。
- [ ] 搜索不会泄露未授权媒体库的条目。
- [ ] 后台接口无权限返回 403。
- [ ] 最后一个 owner 不能被删除或禁用。
- [ ] 旧 `default` 用户进度和收藏迁移后仍存在。
- [ ] 现有测试通过，`/api/*` 兼容路径不被破坏。
- [ ] 升级后旧会话失效，重新登录成功。
- [ ] 迁移可重复执行，不重复创建数据。

## 九、下一步（验收通过后）

进入 Step 1：按本文 schema 修改 SQLite，并同时接入认证/权限中间件与迁移；数据库改动和权限检查同批验收。

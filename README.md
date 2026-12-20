# MMA 媒体库工作台 · v2

MMA（Media Library Dashboard）v2：Go 后端 + Vite/TypeScript 双前端（viewer 前台 / admin 后台），单个静态二进制，内置 SQLite（纯 Go `modernc.org/sqlite`，`CGO_ENABLED=0` 可交叉编译），无运行时依赖。

- 当前版本：**V1.02.1**
- 端口：由 `mma.yaml` 的 `server.port` 决定（默认 `9212`）
- 前端：`web/viewer` + `web/admin`（Vite + TS），构建产物在 `internal/web/dist/`，通过 `//go:embed` 打入二进制
- 仓库分支：`refactor/v2`

## 功能概览

**前台（viewer）**
- 首页（Hero 轮播、最新入库、媒体库横排、继续播放）、搜索（中英文）、媒体库列表/分页、电影详情、系列/季/单集详情
- 播放器：ArtPlayer / DPlayer / 原生 video 三引擎切换，字幕（VTT）、多版本切换、播放详情弹层
- 单集粒度的已看/收藏/播放进度（`media_user` + `play_progress`），剧集「已看」由全部集推导
- 收藏页、继续播放页、浏览记录

**后台（admin）**
- 登录/会话（持久化）、RBAC 角色权限（`docs/MULTIUSER-PERMISSIONS.md`）、首次登录强制改密 `must_change_pw`
- 媒体库管理（增删、路径映射、单库重扫）、扫描状态、实时监控（catalog watcher + SSE）
- 浏览记录统计、运行日志、MDCNG 总览/任务/刮削记录/演员管理/数据源、查缺补漏
- 系统设置（功能开关、路径映射、MDCNG 连接、通知设置 TG、卡片显示、Webhook）

**Emby 兼容层**
- `/emby/*` 客户端接入（`embyCompatVersion 4.8.11.0`）：认证、Views、Items、PlaybackInfo、Sessions、NextUp、字幕 VTT、推荐/相似/人物/搜索提示、Counts/Genres/Filters 等
- 请求审计日志 `emby_access.log`（只记 >=400，不含 query/token）

**Webhook / 事件流**
- 统一事件出口 `s.emit(level, category, action, message, data)`：内存环 200 条 + SSE `event` 帧 + 签名投递
- 投递：`X-MMA-Event` / `X-MMA-Delivery` / `X-MMA-Timestamp` / `X-MMA-Signature: sha256=HMAC(secret, timestamp+"."+body)`，失败重试 3 次，记录 `webhook_delivery`（保留最近 1000 条，含完整 payload）
- 配置：管理端面板或 `mma.yaml` 顶层 `webhooks:`；`system` 段 `webhook_enabled` / `webhook_allow_private` / `webhook_endpoints`
- 入站：`POST /api/webhook/inbound`（`X-MMA-Token` / Bearer / `?token=`，对 `system.webhook_inbound_token` 常量时间比较）
- 日志检索与重发：`GET /api/webhook/log`（level/category/action/ok/q/since/until/limit/offset）、`GET /api/webhook/events`、`POST /api/webhook/retry`
- 事件接入：`audit.*`、`scan.*`、`notify.failed`、`item.*`、`config.changed`、`transcode.busy`、`mdc.unreachable`、`mdc.task.failed`、`emby.api_error`、`emby.upstream_error`、`emby.access_error`

## 快速开始

### 直接运行二进制

```bash
# 编译（纯 Go，前端已嵌入）
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o dist/mma ./cmd/mma

# 生成示例配置
./dist/mma -init-config ./mma.yaml

# 按配置启动
./dist/mma --config ./mma.yaml

# 健康检查
./dist/mma --config ./mma.yaml -healthcheck
```

未指定 `--config` 时依次查找 `./mma.yaml`、`./config/mma.yaml`、程序目录、`/etc/mma/mma.yaml`。完整配置说明见 [docs/CONFIGURATION.md](docs/CONFIGURATION.md)。

### Docker

```bash
mkdir -p data
# 把 mma.yaml 放进 data/
docker compose up -d --build
```

镜像为多阶段构建（node:22-alpine → golang:1.24-alpine → scratch），配置与数据通过 `/data` 挂载，不再写死 `MMA_*` 路径（需要时仍可用环境变量覆盖）。

## 登录鉴权

在 `mma.yaml` 里配置：

```yaml
auth:
  user: admin
  pass: change-me
```

或用 `MMA_AUTH_USER` / `MMA_AUTH_PASS` 覆盖。`auth.user` / `auth.pass` 留空时关闭鉴权。启用后：

- `GET /` 未登录显示登录页；`GET /healthz` 免登录
- 其余 `/api/*` 需要会话 Cookie；`/api/webhook/inbound` 免会话但需入站 Token
- 会话持久化到 `<storage.data_dir>/mma_sessions.json`（0600），重启后仍有效
- 提供 `POST /api/login`、`GET /api/me`、`POST /api/logout`、`POST /api/me/password`

## 目录结构

```
mma-v2/
├── cmd/mma/main.go            # 入口：--config / --init-config / -healthcheck
├── internal/config/           # YAML 配置加载、环境变量覆盖、路径解析
├── internal/server/           # 业务实现（单包多文件，60+ 测试）
│   ├── config.go / store.go   # 配置存储、SQLite 连接池、进度、统计
│   ├── rbac.go / auth.go      # 用户、角色、会话、权限、审计
│   ├── catalog_*.go           # catalog 本地索引、扫描、watcher、FTS
│   ├── emby*.go / proxy.go    # Emby 兼容层、媒体代理、转码
│   ├── webhook.go             # 事件流、签名投递、入站、日志检索、重发
│   ├── notify.go / gaps.go    # TG 通知、查缺补漏、MDCNG 桥接
│   └── *_test.go
├── internal/web/              # //go:embed 前端构建产物（dist/viewer、dist/admin）
├── web/                       # Vite + TS 前端源码（viewer / admin / shared）
├── pc-client/                 # Electron PC 客户端
├── docs/                      # 配置、权限、回归、重构文档
├── Dockerfile / docker-compose.yml / Makefile
└── go.mod / go.sum
```

## 开发与验证

```bash
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...
cd web && npm run build          # 重新生成 internal/web/dist/
CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /tmp/mma ./cmd/mma
```

## 版本号规则

`V<主>.<次>.<补>`，补位只允许 1–9 一位数字（不出现两位）：

- `V1.02.1` → `V1.02.2` → … → `V1.02.9`
- 补位满 9 后进位：`V1.02.9` → `V1.03.0`（次位 +1，补位归 0）

变更记录见 [CHANGELOG.md](CHANGELOG.md)，重构过程见 [docs/V2-REFACTOR.md](docs/V2-REFACTOR.md)。

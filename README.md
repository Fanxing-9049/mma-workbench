# MMA 媒体库工作台 · v2

MMA 媒体库工作台的 v2 重构分支：以早期 Go 重构包为骨架，逐步迁入 `v1.01.15` 的全部功能。
当前阶段是 **Phase 1 基线**（38 个原有路由 + YAML 配置 + 登录/会话），完整功能仍在迁移中。

- 版本线：v2 开发期（独立于现有 `v1.01.15`）
- 默认端口：`9212`
- 运行时依赖：无（纯 Go + `modernc.org/sqlite`，`CGO_ENABLED=0` 可交叉编译）
- 前端：`internal/web/assets/mma.html` + `artplayer.js` + `dplayer.js`，通过 `//go:embed` 打入二进制

## 快速开始

### 直接运行二进制

```bash
# 编译
make build

# 生成示例配置
./dist/mma -init-config ./mma.yaml

# 按配置启动
./dist/mma --config ./mma.yaml

# 健康检查
./dist/mma --config ./mma.yaml -healthcheck
```

未指定 `--config` 时，会依次查找 `./mma.yaml`、`./config/mma.yaml`、程序目录、`/etc/mma/mma.yaml`。
完整配置说明见 [docs/CONFIGURATION.md](docs/CONFIGURATION.md)。

### Docker

```bash
mkdir -p data
# 把 mma.yaml 放进 data/，或先运行容器后用默认配置
docker compose up -d --build
```

镜像内不再写死 `MMA_*` 路径；配置通过挂载的 `/data/mma.yaml` 提供。

## 登录鉴权

在 `mma.yaml` 里同时配置：

```yaml
auth:
  user: admin
  pass: change-me
```

或用 `MMA_AUTH_USER` / `MMA_AUTH_PASS` 覆盖。启用后：

- `GET /` 未登录时显示登录页
- `GET /healthz` 无需登录
- 其余 `/api/*` 需要会话 Cookie
- 会话持久化到 `<storage.data_dir>/mma_sessions.json`（0600），重启后仍有效
- 提供 `POST /api/login`、`GET /api/me`、`POST|GET /api/logout`

`auth.user` / `auth.pass` 留空时关闭鉴权。

## 当前路由

- 页面：`GET /`、`/healthz`
- 配置/能力：`GET /api/capabilities`、`GET/POST /api/libs`、`POST /api/features`、`GET /api/config`、`GET /api/fs/list`
- MDC 只读：`GET /api/stats`、`/api/tasks`、`/api/ids`、`/api/overview`、`/api/actresses`、`/api/logs`、`/api/avatar`、`/api/mdc/task`、`/api/home/mdc_latest`、`POST /api/action`
- 文件夹库：`GET /api/lib/items`、`/api/lib/detail`、`/api/lib/play`、`/api/lib/file`、`/api/lib/poster`、`/api/local/stream`、`GET /img`、`GET /api/home/lib_latest`
- Emby：`GET /api/emby/items`、`/api/emby/detail`、`/api/emby/play`、`/api/emby/playlist`、`/api/emby/overview`、`/api/emby/poster`、`/api/emby/image`、`/api/emby/stream`、`/api/emby/media`、`GET /api/home/latest`、`POST /api/emby/action`、`POST /api/emby/progress`

## 目录结构

```
mma-v2/
├── cmd/mma/main.go            # 入口：--config / --init-config / -healthcheck
├── internal/config/           # YAML 配置加载、环境变量覆盖、路径解析
├── internal/server/           # 业务实现（单包多文件）
│   ├── config.go              # 配置转换、YAML/JSON 配置存储
│   ├── auth.go                # 登录、会话持久化、鉴权中间件
│   ├── features.go            # 媒体库、fs 浏览、MDC 探测、磁盘信息
│   ├── store.go               # SQLite 只读连接池、进度、统计
│   ├── emby.go / folder.go / nfo.go / proxy.go / routes.go / http.go / util.go
│   └── *_test.go
├── internal/web/              # //go:embed 前端资源
├── docs/                      # 配置与重构说明
├── pc-client/                 # Electron PC 客户端
├── Dockerfile / docker-compose.yml / Makefile
└── go.mod / go.sum
```

## 开发与验证

```bash
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 go build -o /tmp/mma ./cmd/mma
```

## 重构进度

见 [docs/V2-REFACTOR.md](docs/V2-REFACTOR.md)。

- Phase 0：导入骨架、基线测试通过
- Phase 1：YAML 配置、环境变量覆盖、登录/会话持久化、默认路径脱敏
- 后续：catalog 索引/SSE、完整媒体功能、前端 TS+Vite 拆分、旧版/新版双跑验收

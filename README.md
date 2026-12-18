# MMA 媒体库工作台 · Go 版

`mma-1.0.0`（Python 单文件服务端 + 单文件前端）的完整 Go 移植：单静态二进制、内嵌前端资源，
兼容原版全部 HTTP API、环境变量、配置文件格式与 Docker 部署方式。

- 版本：`1.0.0-go`
- 默认端口：`9212`
- 运行时依赖：**无**（纯 Go + 纯 Go SQLite 驱动 `modernc.org/sqlite`，`CGO_ENABLED=0` 可交叉编译）
- 前端：沿用原包的 `mma.html` + `artplayer.js` + `dplayer.js`，通过 `//go:embed` 打进二进制

## 功能（与原版一致）

- **首页**：按媒体库的最近入库轮播；支持文件夹库与 Emby 库
- **Emby 媒体库**：直读 Emby `library.db`（只读），对接 Emby REST API（刷新、NFO 回写、播放进度上报、多版本）
- **MDCNG 只读数据面**：总览、刮削记录（分页/搜索/筛选/批量操作）、演员、日志、配置、头像
- **文件夹库**：不需要 Emby，扫目录读 `.nfo` / `poster` / `fanart`，多版本识别，本地 Range 流式播放
- **媒体代理**：`strm302 -> 115 CDN` 直链解析（90s 缓存 + 403 强制刷新重试）、curl UA、Range 透传
- **空状态**：无数据库 / 无媒体库时正常启动，首页给出 3 步引导
- **PC 客户端**：继续使用原包 `pc-client/` 的 Electron 壳，指向本服务地址即可

## 快速开始

### Docker（推荐）

```bash
mkdir -p mma/data
docker compose up -d --build
# 打开 http://本机IP:9212
```

镜像为多阶段构建：`golang:1.24-alpine` 编译 → `scratch` 运行（仅静态二进制 + CA 证书，约 12MB）。
健康检查使用二进制内置的 `-healthcheck`（请求 `/api/capabilities`）。

### 直接运行二进制

```bash
# 交叉编译（linux/amd64、linux/arm64）
make cross

# 本机运行
MMA_DATA_DIR=./data MMA_MDC_DB=/path/to/mdc_ng.db ./dist/mma
```

## 目录结构

```
mma-go/
├── cmd/mma/main.go            # 入口：配置加载、启动、优雅退出、-healthcheck
├── internal/server/           # 业务实现（单包多文件）
│   ├── config.go              # 环境变量、PATH_MAP、DISKS、mma_config.json 读写
│   ├── features.go            # 媒体库规范化、fs 浏览、MDC 探测/开关、磁盘信息、脱敏
│   ├── store.go               # SQLite 只读连接池、task 行转换、progress.json、统计
│   ├── emby.go                # Emby DB/REST、详情、多版本、播放、进度、条目、动作、首页
│   ├── folder.go              # 文件夹库扫描、详情、多版本、播放、图片、本地流白名单
│   ├── nfo.go                 # NFO 解析（ET 语义 + 正则语义）、海报/艺术图查找、版本标签
│   ├── proxy.go               # strm302 解析缓存、115 CDN Range 代理
│   ├── routes.go              # 全部 HTTP 路由（GET/POST）与 MDC 只读/动作接口
│   ├── http.go / util.go / disk_*.go
│   └── *_test.go              # 单元/集成测试（含假 Emby/MDC/strm302/CDN 上游）
├── internal/web/              # //go:embed 前端资源（assets/）
├── docs/                      # 配置说明、空状态说明（同原版）
├── Dockerfile / docker-compose.yml / Makefile
└── go.mod / go.sum
```

## 开发与验证

```bash
go vet ./...
go test ./...          # 约 9 秒，覆盖全部端点、代理、动作、缓存、NFO、Range
make cross             # 交叉编译 linux/amd64 + linux/arm64
```

与 Python 原版的对拍脚本见 `_work/20261215-mma-rebuild-choice/bench/parity_full.py`：
同一套夹具 + 同一个假上游，对两个服务端跑 120 个相同请求，结果 0 处非预期差异，上游调用序列一致。

## 与原版 Python 的差异（均为有意修复）

1. **`/img?p=` 路径穿越修复**：原版 `host_path()` 只做字符串前缀匹配，`/img?p=/av1/../secret.txt` 可读库根外文件；
   Go 版先规范化路径并做 realpath 包含校验。
2. **线程安全**：原版全局 TTL dict 在 `ThreadingHTTPServer` 下多数无锁；Go 版全部加锁并采用连接池。
3. **`/api/emby/stream`**：原版硬编码 `http://<Host>:8096`；Go 版使用 `MMA_EMBY_URL`（默认回环地址时仍按请求 Host + 该端口拼装，兼容原有局域网用法）。
4. **HTTP/1.1 keep-alive**：使用 `net/http`，替代原版 HTTP/1.0 每请求一线程；支持 HEAD。
5. **SQLite 连接池**：`database/sql` 复用只读连接（`mode=ro`），不再每请求新建连接。
6. **跨平台路径判断**：`/api/local/stream` 白名单用 `filepath.Rel` 包含判断（原版在 Windows 上因硬编码 `/` 会误拒合法文件）。
7. 其余 API 响应字段、状态码、错误结构、缓存 TTL、上游请求顺序与原版保持一致（对拍验证）。

## 环境变量

与原版完全一致（共 19 个 `MMA_*`），详见 [docs/CONFIGURATION.md](docs/CONFIGURATION.md)。常用：

| 变量 | 默认 | 说明 |
|---|---|---|
| `MMA_PORT` | `9212` | 监听端口 |
| `MMA_HOST` | `0.0.0.0` | 监听地址 |
| `MMA_DATA_DIR` | `<exe>/data` | 数据目录 |
| `MMA_CONFIG` / `MMA_PROGRESS` | `<data>/mma_config.json` / `progress.json` | 配置/进度文件 |
| `MMA_MDC_DB` / `MMA_MDC_API` | — | MDC 数据库与后端地址 |
| `MMA_MDC` | 自动探测 | `1/0` 强制开/关 MDC 集成 |
| `MMA_EMBY_DB` / `MMA_EMBY_URL` / `MMA_EMBY_AUTH_DB` / `MMA_PS_DB` | — | Emby 对接 |
| `MMA_PATH_MAP` | `/av1/=/vol1/1000/媒体库/115/;…` | 容器路径 → 宿主路径映射 |
| `MMA_DISKS` | `115 媒体库=/vol1/1000/媒体库/115;…` | 存储空间展示 |
| `MMA_PROXY_ALLOW` | 空（不限制） | 媒体代理上游主机白名单（逗号分隔） |
| `MMA_NO_EMBY` | — | `1` 禁用 Emby 探测 |

## API 一览

- 页面/静态：`GET /`、`/static/artplayer.js`、`/static/dplayer.js`
- 能力与配置：`GET /api/capabilities`、`GET/POST /api/libs`、`POST /api/features`、`GET /api/config`、`GET /api/fs/list`
- MDC 只读：`GET /api/stats`、`/api/tasks`、`/api/ids`、`/api/overview`、`/api/actresses`、`/api/logs`、`/api/avatar`、`/api/mdc/task`、`/api/home/mdc_latest`、`POST /api/action`
- 文件夹库：`GET /api/lib/items`、`/api/lib/detail`、`/api/lib/play`、`/api/lib/file`、`/api/lib/poster`、`/api/local/stream`、`GET /img`、`GET /api/home/lib_latest`
- Emby：`GET /api/emby/items`、`/api/emby/detail`、`/api/emby/play`、`/api/emby/playlist`、`/api/emby/overview`、`/api/emby/poster`、`/api/emby/image`、`/api/emby/stream`、`/api/emby/media`、`GET /api/home/latest`、`POST /api/emby/action`、`POST /api/emby/progress`

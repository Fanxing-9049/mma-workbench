# 配置说明（CONFIGURATION）

本文档覆盖：所有环境变量、`mma_config.json` 配置文件、路径映射、媒体目录约定、Emby 接入、MDCNG 接入、Docker 挂载、备份与升级。

---

## 1. 启动时读取的东西

服务启动时按下面顺序决定路径（环境变量 > 默认值）：

```
程序目录 APP_DIR      = 脚本所在目录
数据目录 DATA_DIR     = $MMA_DATA_DIR 或 APP_DIR/data
配置文件 CONFIG_FILE  = $MMA_CONFIG    或 DATA_DIR/mma_config.json
进度文件 PROGRESS_FILE= $MMA_PROGRESS  或 DATA_DIR/progress.json
```

- 配置文件不存在也没关系：服务照常启动，视为 0 个媒体库（首次配置引导）。
- 第一次保存媒体库/功能开关时会自动创建 `mma_config.json`。
- 播放进度保存在 `progress.json`（按 条目+版本 记录，最多 3000 条）。

---

## 2. 环境变量总表

### 2.1 基础

| 变量 | 默认值 | 说明 |
|---|---|---|
| `MMA_PORT` | `9212` | 监听端口 |
| `MMA_HOST` | `0.0.0.0` | 监听地址 |
| `MMA_DATA_DIR` | `<程序目录>/data` | 数据目录（Docker 里 `/data`） |
| `MMA_CONFIG` | `<DATA_DIR>/mma_config.json` | 媒体库配置文件 |
| `MMA_PROGRESS` | `<DATA_DIR>/progress.json` | 本地播放进度文件 |
| `MMA_MDC` | 自动 | `1/0` 强制开/关 MDCNG 集成，覆盖配置文件与自动探测 |
| `MMA_NO_EMBY` | 未设置 | `1` 强制按「Emby 服务端离线」处理（调试离线播放用） |
| `MMA_AUTH_USER` | 未设置 | 服务端登录用户名；与 `MMA_AUTH_PASS` 同时设置才启用鉴权 |
| `MMA_AUTH_PASS` | 未设置 | 服务端登录密码；启用后 `/api/*` 与 `/admin` 需登录，Cookie `mma_session` 有效期 30 天 |

### 2.2 媒体目录与路径映射

| 变量 | 默认值（Docker 镜像） | 说明 |
|---|---|---|
| `MMA_PATH_MAP` | `/av1/=/media/115/` | 逻辑前缀 → 实际目录，`;` 分隔，如 `/av1/=/media/115/;/av/=/media/cloud/` |
| `MMA_EMBY_MEDIA_PREFIX` | `/Media/115/` | Emby `library.db` 里 `Path` 字段的前缀（通常不改） |
| `MMA_EMBY_MEDIA_HOST` | `/media/115/` | 上面这个前缀对应的实际目录（Emby 路径 → 本机文件） |
| `MMA_DISKS` | `媒体库=/media/115` | 首页/顶栏「存储空间」显示的目录，`名称=路径;名称=路径` |
| `MMA_PROXY_ALLOW` | 空 | `/api/emby/media` 额外允许的上游主机，逗号分隔；默认只放行 115/CDN、PS 同主机、本机/回环地址，空=不额外放行 |
| `MMA_CATALOG` | `1` | 启用本地索引库；`0` 走旧 Emby/本地补丁路径 |
| `MMA_CATALOG_SKIP_SCAN` | `0` | `1` 时任何情况下都不在启动时扫描（完全交给 watcher/手动重扫） |
| `MMA_CATALOG_SCAN_ON_START` | `0` | 默认仅首次启动全量扫描；设为 `1` 可在每次启动强制重扫 |

**路径三态**（理解这个就不会配错）：

1. **逻辑/容器路径**：`/av1/...`（设置页目录选择器里显示的路径）。
2. **实际/宿主路径**：`/media/115/...`（进程真正能读到的目录，由 `MMA_PATH_MAP` 决定）。
3. **Emby 路径**：`/Media/115/...`（Emby 数据库里存的路径，由 `MMA_EMBY_MEDIA_PREFIX` ↔ `MMA_EMBY_MEDIA_HOST` 转换）。

文件夹库：在设置页选 `/av1/xxx` 即可，后端通过 `MMA_PATH_MAP` 转成实际目录扫描。
Emby 库：库路径存 `/Media/115/...`，读文件时转成 `MMA_EMBY_MEDIA_HOST` 下的实际路径。

### 2.3 Emby（可选）

| 变量 | 默认值（Docker 镜像） | 说明 |
|---|---|---|
| `MMA_EMBY_DB` | `/emby/library.db` | Emby `library.db` 路径（只读）。不存在 → 不启用 Emby 库 |
| `MMA_EMBY_AUTH_DB` | `/emby/authentication.db` | Emby `authentication.db`（上报进度用的用户 token，可选） |
| `MMA_EMBY_URL` | `http://emby:8096` | Emby 服务端地址（在线时查编码/进度；离线自动降级） |
| `MMA_PS_DB` | `/ps2115/ps.db` | ps2115 设置库（取 `emby_api_key`，可选） |

- 不挂 Emby 也能用：Emby 库列表为空，文件夹库完全独立可用。
- 挂了 `library.db` 但 Emby 服务端没开：自动走「离线直读」（读 `.strm` 里的 URL / 本地文件），进度存本地。
- Docker 里要连宿主机 Emby，把 `MMA_EMBY_URL` 改成 `http://172.17.0.1:8096` 或 `http://host.docker.internal:8096`。

### 2.4 MDCNG 刮削（可选）

| 变量 | 默认值（Docker 镜像） | 说明 |
|---|---|---|
| `MMA_MDC_DB` | `/mdc/mdc_ng.db` | MDCNG 数据库（只读） |
| `MMA_MDC_API` | `http://mdc:9207` | MDCNG 后端 API |
| `MMA_MDC_CONFIG` | `/mdc/config.json` | MDCNG 配置（「数据源」页只读展示） |
| `MMA_ACTOR_PHOTOS` | `/mdc/actor_photos` | 演员头像目录 |

自动探测规则：`mdc_ng.db` 可读 **且** MDC API 可达才启用；否则 `mdc=false`，界面隐藏「MDCNG」菜单组，相关接口返回 404。也可以在「设置 → 功能开关」手动开关（写进配置文件 `features.mdc`）。

安装后可直接在后台 **设置 → MDCNG 连接** 填写并保存 `mdc_api` / `mdc_db` / `mdc_config` / `actor_photos`（写入 `mma_system.json`），无需改环境变量；容器部署时仍需把 MDC 数据目录挂载进容器（见 5.3）。

---

## 3. 配置文件 `mma_config.json`

```json
{
  "libraries": [
    {
      "name": "我的电影",
      "source": "folder",
      "path": "/av1/电影",
      "home_rail": true,
      "emby_page": false
    },
    {
      "name": "小姐姐A",
      "source": "emby",
      "path": "/Media/115/R+18/JAV/A",
      "home_rail": true,
      "emby_page": true
    }
  ],
  "features": { "mdc": null }
}
```

| 字段 | 说明 |
|---|---|
| `name` | 库名（唯一），显示在首页轮播标题和侧栏 |
| `source` | `folder`（扫目录，不需要 Emby）或 `emby`（查 Emby `library.db`） |
| `path` | `folder`：逻辑路径 `/av1/...` 或实际路径；`emby`：`/Media/...` 路径 |
| `home_rail` | 是否在首页显示轮播 |
| `emby_page` | 是否显示在「Emby 媒体库」页（仅 `emby` 库有效） |
| `features.mdc` | `null`=自动探测，`true`/`false`=强制开关 |

- 所有库都可以在「设置 → 媒体库管理」增删改，保存后立即生效并清缓存。
- 直接手改 JSON 也行，改完重启服务（或刷新页面触发重新读取）。
- 没有 `libraries` 字段的旧配置：有 `emby.libs`/`home.rails` 时按旧格式兼容（27 个 JAV 库）；两个都没有则视为 0 个库。

---

## 4. 媒体目录约定

### 文件夹库

```
/av1/我的电影/                    ← 设置页里选的库根目录
├── 影片A (2024)/
│   ├── 影片A.mp4                ← 视频（.mp4 .mkv .avi .mov .ts .m2ts .flv .wmv .rmvb .strm）
│   ├── 影片A.nfo                ← 可选：title/plot/studio/year/premiered/runtime/num/actor/genre/tag
│   ├── poster.jpg               ← 可选：也认 poster.png / folder.jpg / cover.jpg / *poster*.jpg
│   ├── fanart.jpg               ← 可选：背景图，也认 *fanart* / *backdrop* / *thumb*
│   └── 影片A.strm               ← 可选：115 直链文本文件（与本地视频同目录时本地文件优先）
└── 影片B/
    └── 影片B.strm               ← 只有 strm 也能播（走 /api/emby/media 代理 115 直链）
```

- 扫到「含视频文件的目录」算一部，最多向下 4 层，单库上限 2000 部，结果缓存 60 秒。
- 多版本：同一目录里多个视频/strm 文件自动成为版本（标签取自文件名：`4K`/`1080p`/`720p`/`LTX` 等，否则「默认」）。
- `.nfo` 里 `plot` 会去掉 HTML 标签显示。
- 视频目录只读挂载即可（`-v /path:/media/115:ro`），程序只写 `/data`。

### Emby 库

沿用 Emby 的目录结构（每个片子一个文件夹，`poster.jpg`、`fanart.jpg`、同名 `.nfo`、`.strm`），
路径按 `/Media/115/...` 存，实际目录由 `MMA_EMBY_MEDIA_HOST` 指定。

---

## 5. Docker 部署详解

### 5.1 最小部署（纯文件夹库，不接 Emby）

```yaml
services:
  mma:
    image: mma-workbench:1.0.0
    build: .
    container_name: mma
    restart: unless-stopped
    ports: ["9212:9212"]
    volumes:
      - ./data:/data
      - /path/to/media:/media/115:ro
```

容器内 `/av1` 已映射到 `/media/115`；在设置页选 `/av1/xxx` 即可。

### 5.2 接入 Emby 数据库

```yaml
    environment:
      MMA_EMBY_URL: http://172.17.0.1:8096
    volumes:
      - /path/to/emby/config/data:/emby:ro
```

`MMA_EMBY_DB=/emby/library.db`、`MMA_EMBY_AUTH_DB=/emby/authentication.db` 镜像已默认设好。
容器内无法用 `127.0.0.1` 访问宿主机，Emby 在线接口需要改 `MMA_EMBY_URL`；不改也不影响离线播放。

### 5.3 接入 MDCNG（可选）

```yaml
    volumes:
      - /path/to/mdc/data:/mdc:ro
    environment:
      MMA_MDC_API: http://172.21.0.2:9207
```

### 5.4 挂载多个视频目录

```yaml
    volumes:
      - ./data:/data
      - /disk1/media:/media/115:ro
      - /disk2/media:/media/cloud:ro
    environment:
      MMA_PATH_MAP: /av1/=/media/115/;/av/=/media/cloud/
      MMA_DISKS: 媒体库=/media/115;网盘=/media/cloud
```

### 5.5 镜像自带环境变量（Dockerfile 里已设）

`MMA_PORT=9212`、`MMA_DATA_DIR=/data`、`MMA_CONFIG=/data/mma_config.json`、`MMA_PROGRESS=/data/progress.json`、
`MMA_PATH_MAP=/av1/=/media/115/`、`MMA_EMBY_MEDIA_PREFIX=/Media/115/`、`MMA_EMBY_MEDIA_HOST=/media/115/`、
`MMA_EMBY_DB=/emby/library.db`、`MMA_EMBY_AUTH_DB=/emby/authentication.db`、`MMA_EMBY_URL=http://emby:8096`、
`MMA_PS_DB=/ps2115/ps.db`、`MMA_MDC_DB=/mdc/mdc_ng.db`、`MMA_MDC_API=http://mdc:9207`、`MMA_DISKS=媒体库=/media/115`。

### 5.6 健康检查

镜像自带 `HEALTHCHECK`：每 30 秒请求 `/api/capabilities`。默认镜像未启用鉴权（未设置 `MMA_AUTH_USER`/`MMA_AUTH_PASS`）；如果自行在镜像里启用鉴权，健康检查请求会返回 401，请改用带 Cookie 的检查或去掉该 HEALTHCHECK。

---

## 6. 反向代理（可选）

```nginx
location / {
    proxy_pass http://127.0.0.1:9212;
    proxy_set_header Host $host;
    proxy_buffering off;          # 视频流/进度接口不要缓冲
    proxy_read_timeout 3600s;
    client_max_body_size 0;
}
```

设置 `MMA_AUTH_USER` / `MMA_AUTH_PASS` 可启用服务端登录（`/api/*` 与 `/admin` 未登录返回 401/登录页）；未设置时保持旧行为，公网暴露建议开启鉴权或额外套 Basic Auth / 只走内网/VPN。

---

## 7. 备份与升级

- **备份**：整个 `/data` 目录（`mma_config.json` + `progress.json`）。
- **升级**：替换镜像/程序文件，保留 `/data` 挂载即可，配置和进度都在里面。
- 不写任何媒体文件；Emby/MDCNG 数据库只读。

---

## 8. 故障排查

| 现象 | 检查 |
|---|---|
| 首页提示「还没有配置媒体库」 | 设置页添加文件夹库；确认挂载路径与 `MMA_PATH_MAP` 对得上 |
| 库有了但显示没有内容 | 容器内目录里是否真有视频文件；`docker exec mma ls /media/115`；改配置后等 60 秒缓存或重启 |
| 文件夹库点开不能播 | 视频编码浏览器不支持（如 HEVC/AC3）时自动走 ffmpeg 转码兜底；仍失败可换外部播放器或 mp4(H.264/AAC) |
| `.strm` 播不了 | 确认 strm 里的 URL 本机可访问；115 链接需要走 `/api/emby/media`（程序自动做）；必要时设置 `MMA_PROXY_ALLOW` |
| Emby 库看不到 | `MMA_EMBY_DB` 路径是否存在；配置里的 `path` 是否 `/Media/115/...` 且与库对应 |
| Emby 服务端关了 | 正常，自动离线直读；状态在「设置 → 运行信息」查看 |
| MDC 菜单不见了 | 自动探测未通过：检查 `MMA_MDC_DB` 和 `MMA_MDC_API`，或在设置页手动开启 |


---

## 9. 手机浏览器与 PWA

- 手机直接访问 `http://服务器IP:9212` 即可使用：窄屏下侧栏变为底部 5 项导航，库页 2 列卡片，详情/播放器全屏，表格可横向滑动。
- 已内置 PWA：`/manifest.webmanifest`、`/sw.js`、`/icon-192.png`、`/icon-512.png`、`/apple-touch-icon.png`。
  - **HTTPS（或 localhost）**：Android Chrome 菜单「安装应用/添加到主屏幕」，iOS Safari 分享→「添加到主屏幕」，以独立窗口运行，壳资源离线可开。
  - **局域网纯 HTTP**：页面与播放正常，浏览器不会注册 Service Worker，也不会出现安装提示；需要 PWA 时在前面套一层 HTTPS 反向代理（Caddy/Nginx + 证书）。
- Service Worker 只缓存壳（HTML/JS/图标/manifest），`/api/*`、图片、视频流一律不缓存，不会影响进度和播放。

## 10. 界面风格

v1.0.2 起前端改为 KKB 风格：墨黑底 `#0f0e0c`、琥珀金强调 `#e8a93a`、衬线标题、顶部横向导航（手机端为底部 5 项导航）、首页 Hero 轮播 + 按库横向海报行。全部由 `app/mma.html` 内的 CSS 完成，后端 API 与配置项无变化，无需任何额外设置。

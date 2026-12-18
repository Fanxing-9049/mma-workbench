# 配置说明（CONFIGURATION）

从本版开始，MMA 使用 **单文件 YAML** 作为主配置，环境变量只做覆盖，不再把 Docker 路径写死在镜像里。
本地二进制、Docker、systemd 都使用同一套配置逻辑。

---

## 1. 配置来源与优先级

优先级从高到低：

1. 命令行 `--config /path/mma.yaml`
2. 环境变量 `MMA_*`
3. YAML 配置文件
4. 本地默认值

未指定 `--config` 时，按下面顺序查找第一个存在的 YAML：

```
./mma.yaml
./mma.yml
./config/mma.yaml
./config/mma.yml
<程序目录>/mma.yaml
<程序目录>/mma.yml
<程序目录>/config/mma.yaml
/etc/mma/mma.yaml
```

- 没有任何配置文件时使用本地默认值（端口 `9212`、数据目录为当前工作目录），首次在后台保存配置时生成当前目录的 `mma.yaml`。
- 配置文件里的相对路径按 **配置文件所在目录** 解析，不按进程当前目录。
- 命令行 `--init-config /path/mma.yaml` 可生成示例配置并退出；文件已存在时不会覆盖。
- `--config` 指向的文件不存在时直接报错退出，避免误以为加载了配置。

---

## 2. YAML 配置示例

```yaml
server:
  host: 0.0.0.0
  port: "9212"
  html: /opt/mma/app/mma.html
  proxy_allow: []

storage:
  data_dir: .
  index_db: ./mma_index.db
  catalog_db: ./mma_catalog.db
  progress: ./progress.json

paths:
  path_map:
    /av1/: /media/115/
  disks:
    媒体库: /media/115
  mdc_scrape_prefix: ""
  mdc_media_prefix: ""

auth:
  user: admin
  pass: change-me

integrations:
  emby:
    url: http://127.0.0.1:8096
    db: /path/to/emby/library.db
    auth_db: /path/to/emby/authentication.db
    media_prefix: /Media/115/
    media_host: /media/115/
    notify_conf: /path/to/emby_notify/user.conf
  mdc:
    api: http://127.0.0.1:9207
    db: /path/to/mdc/mdc_ng.db
    config: /path/to/mdc/config.json
    actor_photos: /path/to/mdc/actor_photos
  ps:
    url: http://127.0.0.1:8080
    db: /path/to/ps2115/ps.db
    config: /path/to/ps2115/config.yaml
  smb:
    user: ""
    pass: ""
    domain: ""

notifications:
  enabled: "0"
  tg_token: ""
  tg_chat_id: ""
  tg_proxy: ""
  tg_api_base: ""
  send_poster: ""
  new_item: ""
  new_episode: ""

catalog:
  enabled: true
  watch: true
  skip_scan: false
  scan_on_start: false
  seed_emby: false
  gaps_warm: false

features:
  mdc: null          # null=自动探测，true/false=强制开关

lib_card_fields: num,title,date

libraries:
  - name: 我的电影
    source: folder
    path: /media/115/电影
    home_rail: true
    emby_page: false
```

- 未配置的 Emby / MDCNG / PS / SMB 集成自动关闭，不报错，也不影响文件夹库使用。
- `auth.user` 和 `auth.pass` 同时非空才启用登录；也支持环境变量 `MMA_AUTH_USER` / `MMA_AUTH_PASS` 覆盖。
- 登录会话持久化到 `storage.data_dir/mma_sessions.json`（0600），重启后 Cookie 仍然有效（默认 30 天）。
- 后台保存系统配置或媒体库时，会原子写回同一个 YAML（临时文件 + fsync + rename，权限 0600），并保留文件里未识别的自定义字段。

---

## 3. 环境变量覆盖

环境变量仍然保留，方便容器/CI 临时覆盖，但不再需要在 Dockerfile 里写死。

| 变量 | 对应 YAML |
|---|---|
| `MMA_PORT` / `MMA_HOST` | `server.port` / `server.host` |
| `MMA_HTML` | `server.html` |
| `MMA_APP_DIR` | 程序资源目录（默认二进制所在目录） |
| `MMA_DATA_DIR` | `storage.data_dir` |
| `MMA_INDEX_DB` | `storage.index_db` |
| `MMA_CATALOG_DB` | `storage.catalog_db` |
| `MMA_PROGRESS` | `storage.progress` |
| `MMA_PATH_MAP` | `paths.path_map`（`;` 分隔） |
| `MMA_DISKS` | `paths.disks`（`;` 分隔） |
| `MMA_MDC_SCRAPE_PREFIX` / `MMA_MDC_MEDIA_PREFIX` | `paths.mdc_scrape_prefix` / `paths.mdc_media_prefix` |
| `MMA_EMBY_URL` / `MMA_EMBY_DB` / `MMA_EMBY_AUTH_DB` | `integrations.emby.*` |
| `MMA_EMBY_MEDIA_PREFIX` / `MMA_EMBY_MEDIA_HOST` | `integrations.emby.media_prefix` / `media_host` |
| `MMA_EMBY_NOTIFY_CONF` | `integrations.emby.notify_conf` |
| `MMA_MDC_API` / `MMA_MDC_DB` / `MMA_MDC_CONFIG` / `MMA_ACTOR_PHOTOS` | `integrations.mdc.*` |
| `MMA_PS_URL` / `MMA_PS_DB` / `MMA_PS_CONFIG` | `integrations.ps.*` |
| `MMA_SMB_USER` / `MMA_SMB_PASS` / `MMA_SMB_DOMAIN` | `integrations.smb.*` |
| `MMA_AUTH_USER` / `MMA_AUTH_PASS` | `auth.user` / `auth.pass` |
| `MMA_CATALOG` | `catalog.enabled` |
| `MMA_CATALOG_WATCH` | `catalog.watch` |
| `MMA_CATALOG_SKIP_SCAN` | `catalog.skip_scan` |
| `MMA_CATALOG_SCAN_ON_START` | `catalog.scan_on_start` |
| `MMA_CATALOG_SEED_EMBY` | `catalog.seed_emby` |
| `MMA_GAPS_WARM` | `catalog.gaps_warm` |
| `MMA_MDC` | `features.mdc` |
| `MMA_PROXY_ALLOW` | `server.proxy_allow`（逗号分隔） |
| `MMA_FFPROBE` / `MMA_FFMPEG` | ffprobe / ffmpeg 可执行文件路径 |

`MMA_CONFIG` 仍兼容旧用法：

- 指向 `.yaml` / `.yml` 时等同 `--config`。
- 指向旧 `mma_config.json` 时触发自动迁移（见第 5 节）。
- `MMA_SYSTEM_CONFIG` 仅用于旧版 `mma_system.json` 迁移读取。

---

## 4. 路径三态

1. **逻辑/界面路径**：如 `/av1/...`，由 `paths.path_map` 映射到实际目录。
2. **实际/宿主路径**：进程真正能读到的目录，如 `/media/115/...`。
3. **Emby 路径**：Emby `library.db` 里的 `/Media/115/...`，由 `integrations.emby.media_prefix` ↔ `media_host` 转换。

文件夹库在后台选 `/av1/xxx` 即可；Emby 库路径存 `/Media/115/...`。

---

## 5. 旧配置自动迁移

首次启动且没有找到 `mma.yaml` 时，如果存在旧配置：

- `MMA_CONFIG` 指向的 `mma_config.json`，或
- 数据目录下的 `mma_config.json` / `mma_system.json`

会自动合并生成 `<数据目录>/mma.yaml`，旧 JSON 文件保留不删，方便回退。
旧配置里的 `path_map` / `disks` 字符串、`features.mdc`、`catalog_watch`、通知、SMB、MDC/PS/Emby 集成都会迁移。

---

## 6. 媒体目录约定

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
- 视频目录只读挂载即可，程序只写 `storage.data_dir`。

### Emby 库

沿用 Emby 的目录结构（每个片子一个文件夹，`poster.jpg`、`fanart.jpg`、同名 `.nfo`、`.strm`），
路径按 `/Media/115/...` 存，实际目录由 `integrations.emby.media_host` 指定。

---

## 7. Docker 部署

镜像里不再设置任何 `MMA_*` 业务路径，只保留 `TZ=Asia/Shanghai`；工作目录为 `/data`。

```yaml
services:
  mma:
    image: whp9049/mma-workbench:1.01.15
    container_name: mma
    restart: unless-stopped
    ports:
      - "9212:9212"
    volumes:
      - ./data:/data
      - /path/to/media:/media/115:ro
```

把 `mma.yaml` 放到宿主机的 `./data/mma.yaml` 即可。首次也可以先启动，然后在 `/admin` 后台配置并保存，程序会生成 `/data/mma.yaml`。

接入 Emby / MDCNG 时，挂载对应数据目录并在 YAML 的 `integrations` 里填容器内路径，例如：

```yaml
integrations:
  emby:
    url: http://172.17.0.1:8096
    db: /emby/library.db
    auth_db: /emby/authentication.db
  mdc:
    api: http://172.21.0.2:9207
    db: /mdc/mdc_ng.db
```

健康检查使用 `/healthz`，不经过鉴权。

---

## 8. 本地二进制运行

```bash
./mma-go --init-config ./mma.yaml   # 可选：生成示例
./mma-go --config ./mma.yaml        # 启动
```

也可以不带参数，程序按第 1 节顺序查找配置；数据目录、索引库、进度、会话都会落在 YAML 配置的 `storage.data_dir` 下。

---

## 9. 反向代理（可选）

```nginx
location / {
    proxy_pass http://127.0.0.1:9212;
    proxy_set_header Host $host;
    proxy_buffering off;          # 视频流/进度接口不要缓冲
    proxy_read_timeout 3600s;
    client_max_body_size 0;
}
```

`auth.user` / `auth.pass` 启用服务端登录（`/api/*` 与 `/admin` 未登录返回 401/登录页）；未设置时关闭鉴权。

---

## 10. 备份与升级

备份 `storage.data_dir` 和 `mma.yaml` 即可（含媒体库、进度、索引库、会话）。升级时替换二进制/镜像，保留配置和数据目录。

---

## 11. 故障排查

| 现象 | 检查 |
|---|---|
| 启动报 `配置文件不存在` | `--config` 路径写错；去掉 `--config` 或先 `--init-config` |
| 端口/数据目录改了不生效 | 环境变量 `MMA_*` 优先级高于 YAML，检查是否还有旧 env |
| 后台保存后 YAML 里字段消失 | 空字符串/空列表会删除对应键；未知顶层字段会保留 |
| 登录重启后失效 | 检查 `storage.data_dir` 是否可写，`mma_sessions.json` 是否生成 |
| Emby 库看不到 | 检查 `integrations.emby.db` 是否存在、`media_prefix`/`media_host` 是否匹配 |
| MDC 菜单不见 | 检查 `integrations.mdc.db` 与 `api`，或设置 `features.mdc: true` |

---

## 12. 手机浏览器与 PWA

- 手机直接访问 `http://服务器IP:9212` 即可使用：窄屏下侧栏变为底部 5 项导航，库页 2 列卡片，详情/播放器全屏，表格可横向滑动。
- 已内置 PWA：`/manifest.webmanifest`、`/sw.js`、`/icon-192.png`、`/icon-512.png`、`/apple-touch-icon.png`。
  - **HTTPS（或 localhost）**：Android Chrome 菜单「安装应用/添加到主屏幕」，iOS Safari 分享→「添加到主屏幕」，以独立窗口运行，壳资源离线可开。
  - **局域网纯 HTTP**：页面与播放正常，浏览器不会注册 Service Worker，也不会出现安装提示；需要 PWA 时在前面套一层 HTTPS 反向代理（Caddy/Nginx + 证书）。
- Service Worker 只缓存壳（HTML/JS/图标/manifest），`/api/*`、图片、视频流一律不缓存，不会影响进度和播放。

## 13. 界面风格

v1.0.2 起前端改为 KKB 风格：墨黑底 `#0f0e0c`、琥珀金强调 `#e8a93a`、衬线标题、顶部横向导航（手机端为底部 5 项导航）、首页 Hero 轮播 + 按库横向海报行。全部由 `app/mma.html` 内的 CSS 完成，后端 API 与配置项无变化，无需任何额外设置。

# MMA 媒体库工作台 v1.01.5

自建媒体库工作台：浏览器里看媒体库、详情页、多版本、内置播放器（ArtPlayer / DPlayer / 原生 video），
**界面为墨黑 + 琥珀金的 KKB 风格（顶部横向导航、首页 Hero 轮播）**，
**不依赖 Emby 也能完整播放**（文件夹库直读本地文件 / .strm 里的 115 直链），有 Emby 数据库时自动接管 Emby 库。

- 版本：`1.01.5`
- 默认端口：`9212`
- 运行环境：Docker（推荐）或任意 Python 3.9+ 环境
- PC 客户端：Electron 桌面壳，见 `pc-client/`

## 包内容

```
mma-1.0.0/
├── app/                 # 服务端程序（单文件 Python + 单文件前端 + 播放器脚本）
│   ├── mma_server.py
│   ├── mma.html
│   ├── artplayer.js
│   └── dplayer.js
├── Dockerfile
├── docker-compose.yml
├── docs/
│   ├── CONFIGURATION.md # 完整配置说明（环境变量 / 配置文件 / 路径映射 / Emby / MDCNG）
│   └── EMPTY-STATE.md   # 空数据库 / 空媒体库时的表现与配置步骤
├── pc-client/           # PC 客户端（Electron）
├── data-example/        # 示例配置
└── README.md
```

## 一、Docker 快速开始（3 步）

```bash
# 1. 准备目录
mkdir -p mma/data
# 2. 启动（默认已挂好示例路径，按需改 docker-compose.yml 里的视频目录）
docker compose up -d
# 3. 打开
http://本机IP:9212
```

或者不用 compose：

```bash
docker run -d --name mma -p 9212:9212 \
  -v /你的/data目录:/data \
  -v /你的/视频目录:/media/115:ro \
  whp9049/mma-workbench:1.01.5
```

启动后：
1. 浏览器打开 `http://IP:9212`。
2. 全新实例会看到「还没有配置媒体库」的引导页（正常，见 `docs/EMPTY-STATE.md`）。
3. 进「设置 → 媒体库管理」，类型选 **文件夹**，点「浏览…」选到视频根目录，勾「首页轮播」，添加即可。
   容器里视频目录显示为 `/av1/...`（映射到宿主机挂载的 `/media/115`）。

> 不需要 Emby。只有想复用已有 Emby `library.db` 时才挂载 Emby 数据（见配置文档）。

## 二、不用 Docker（Python 直接跑）

```bash
cd app
python3 mma_server.py
# 默认 0.0.0.0:9212，配置/进度写到 app/data/ 下
```

常用环境变量（完整列表见 `docs/CONFIGURATION.md`）：

| 变量 | 默认 | 说明 |
|---|---|---|
| `MMA_PORT` | `9212` | 监听端口 |
| `MMA_CONFIG` | `<data>/mma_config.json` | 媒体库配置文件 |
| `MMA_PROGRESS` | `<data>/progress.json` | 本地播放进度 |
| `MMA_PATH_MAP` | `/av1/=/media/115/`（Docker） | 逻辑路径 → 实际目录映射，`;` 分隔 |
| `MMA_EMBY_DB` | `/emby/library.db`（Docker） | Emby `library.db`，不存在则只用文件夹库 |
| `MMA_EMBY_MEDIA_HOST` | `/media/115/`（Docker） | Emby 路径 `/Media/115/...` 对应的实际目录 |
| `MMA_MDC_DB` / `MMA_MDC_API` | 未配置 | MDCNG 可选集成，探测不到自动隐藏 MDC 菜单 |

## 三、功能

- **首页**：按媒体库的最近入库轮播，标题旁「更多 ›」进分页库页（每页 60，滚动/按钮加载）。
- **库页 / 详情页**：卡片点开详情（背景图、海报、元信息、标签、简介、多版本列表），参考 Emby 样式。
- **多版本**：同目录多个视频/strm 文件自动识别为不同版本（如 `1080p`、`LTX`、`4K`），播放器底部下拉切换，详情页也可选。
- **SMB 路径**：媒体库路径支持 `smb://用户:密码@主机[:端口]/共享/子目录` 或 `\\主机\共享\子目录`，按需自动挂载 CIFS（需 `cifs-utils` 与 `SYS_ADMIN`，Docker 已内置），凭据也可放 `mma_system.json` 的 `smb_user` / `smb_pass` / `smb_domain`。
- **外挂字幕**：自动发现视频同目录的 `.srt/.ass/.ssa/.vtt` 字幕（GBK 自动转 UTF-8，统一转 WebVTT），播放条加字幕下拉可切换；详情页有外挂字幕的版本标签尾部显示「外挂字幕」徽标。
- **播放器**：单播放页（alist 风格，顶部只显示标题），三引擎 ArtPlayer / DPlayer / 原生 video；同系列/同库下拉、自动下一页、倍速、全屏、复制直链。
- **脱 Emby**：Emby 服务端离线时自动直读 `.strm` URL 或本地文件（`/api/local/stream` 支持 Range 拖进度），元数据/海报读本地 `nfo/poster`。
- **文件夹库**：完全不需要 Emby，扫目录里含视频的文件夹，读 `.nfo` 标题/简介/演员/标签与 `poster/fanart` 图，可直接播放与看详情。
- **空状态**：无数据库/无媒体库时服务照常启动，首页给出 3 步引导，设置页展示运行信息。
- **移动端 + PWA**：手机浏览器自适应（底部导航、2 列卡片、全屏详情/播放）；支持 manifest + Service Worker，HTTPS 下可「添加到主屏幕」独立运行。

## 四、PC 客户端

```bash
cd pc-client
npm install
npm start          # 开发运行
npm run dist:win   # 在 Windows 上打出安装包/便携版（NSIS + portable）
npm run dist:linux # AppImage
npm run dist:mac   # dmg
```

首次打开输入服务端地址（如 `http://NAS的IP:9212`），点「测试连接」→「连接并进入」。
支持 F11 全屏、Alt+←/→、Ctrl+R、Ctrl+Shift+S 切换服务器、F12 调试、记住窗口大小。
详见 `pc-client/README.md`。

## 五、文档

- `docs/CONFIGURATION.md` — 全部环境变量、配置文件字段、目录约定、路径映射、Emby / MDCNG 接入、反向代理、备份。
- `docs/EMPTY-STATE.md` — 没有数据库/没有媒体库/目录为空时分别是什么样，怎么一步步配置起来。
- `pc-client/README.md` — PC 客户端运行、打包（Windows/Linux/macOS）说明。

## 六、安全说明

- 服务默认无登录鉴权，设计为**内网自用**；暴露公网前请套反向代理加认证。
- `/api/local/stream` 只允许读取媒体库根目录下的文件（realpath 校验）。
- `/api/emby/media` 媒体代理默认不限制上游主机（需代理 115 直链）；可用 `MMA_PROXY_ALLOW=host1,host2` 收紧。
- 看板对 MDCNG 数据库、Emby 数据库只读（SQLite `mode=ro`）。

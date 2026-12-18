# MMA 媒体库工作台 v1.01.15

自建媒体库工作台：浏览器里看媒体库、详情页、多版本、内置播放器（ArtPlayer / DPlayer / 原生 video），
**界面为墨黑 + 琥珀金的 KKB 风格（顶部横向导航、首页 Hero 轮播）**，
**不依赖 Emby 也能完整播放**（文件夹库直读本地文件 / .strm 里的 115 直链），有 Emby 数据库时自动接管 Emby 库。

- 版本：`1.01.15`
- 默认端口：`9212`
- 运行环境：Docker（推荐）或 Linux 二进制（Go 后端，CGO_ENABLED=0）
- PC 客户端：Electron 桌面壳，见 `pc-client/`

## 包内容

```
mma-1.0.0/
├── app/                 # 服务端程序（Go 二进制 + 单文件前端 + 播放器脚本）
│   ├── mma-go
│   ├── mma.html
│   ├── sw.js
│   ├── artplayer.js
│   └── dplayer.js
├── Dockerfile
├── docker-compose.yml
├── docs/
│   ├── CONFIGURATION.md # 完整配置说明（YAML 配置 / 环境变量覆盖 / 路径映射 / Emby / MDCNG）
│   └── EMPTY-STATE.md   # 空数据库 / 空媒体库时的表现与配置步骤
├── pc-client/           # PC 客户端（Electron）
├── data-example/        # 示例配置
└── README.md
```

## 一、Docker 快速开始（3 步）

```bash
# 1. 准备目录和配置（首次可先生成示例，再改路径）
mkdir -p mma/data
# 2. 把 mma.yaml 放到 mma/data/mma.yaml，或先启动后在 /admin 里配置保存
docker compose up -d
# 3. 打开
http://本机IP:9212
```

`docker-compose.yml` 只挂载 `./data:/data` 和视频目录；所有业务路径、Emby/MDC/PS 集成、鉴权都在 `./data/mma.yaml` 里配置，镜像里不再写死任何 `MMA_*` 路径。

或者不用 compose：

```bash
docker run -d --name mma -p 9212:9212 \
  -v /你的/data目录:/data \
  -v /你的/视频目录:/media/115:ro \
  whp9049/mma-workbench:1.01.15
```

启动后：
1. 浏览器打开 `http://IP:9212`。
2. 全新实例会看到「还没有配置媒体库」的引导页（正常，见 `docs/EMPTY-STATE.md`）。
3. 进「设置 → 媒体库管理」，类型选 **文件夹**，点「浏览…」选到视频根目录，勾「首页轮播」，添加即可。
   容器里视频目录显示为 `/av1/...`（由 `mma.yaml` 的 `paths.path_map` 映射到 `/media/115`）。

> 不需要 Emby。只有想复用已有 Emby `library.db` 时才挂载 Emby 数据并在 `integrations.emby` 配置（见配置文档）。

## 二、不用 Docker（Go 二进制直接跑）

```bash
cd app
./mma-go --init-config ./mma.yaml   # 可选：生成示例配置
./mma-go --config ./mma.yaml        # 启动
# 默认 0.0.0.0:9212，配置/进度/索引/会话都写到 storage.data_dir
```

不带 `--config` 时会自动查找 `./mma.yaml`、`<程序目录>/mma.yaml`、`/etc/mma/mma.yaml` 等；旧 `mma_config.json` + `mma_system.json` 首次启动会自动迁移成 `mma.yaml`。

配置文件示例（完整字段见 `docs/CONFIGURATION.md`）：

```yaml
server:
  host: 0.0.0.0
  port: "9212"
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
auth:
  user: admin
  pass: change-me
integrations:
  emby:
    url: http://127.0.0.1:8096
    db: /path/to/emby/library.db
  mdc:
    api: http://127.0.0.1:9207
    db: /path/to/mdc/mdc_ng.db
catalog:
  enabled: true
  watch: true
libraries:
  - name: 我的电影
    source: folder
    path: /av1/电影
    home_rail: true
    emby_page: false
```

环境变量（`MMA_*`）仍可临时覆盖 YAML，优先级：`--config` > 环境变量 > YAML > 本地默认值。

## 三、功能

- **首页**：顶部 Hero 横版全海报轮播（backdrop，无横图回退竖版）、继续播放、最新入库、按媒体库的最近入库轮播；标题旁「更多 ›」进分页库页（每页 60，滚动/按钮加载）。
- **收藏**：收藏页、卡片收藏按钮（导航最右，15px），收藏状态本地持久化。
- **播放增强**：ffmpeg 转码兜底（浏览器不支持的编码自动转码/手动切换）、外部播放器入口（6 个常用播放器）、详情页多版本横排与剧集标签、自动下一集。
- **库管理**：媒体库拖动排序、继续播放「已看」标记、洋马库/Season 目录扫描与海报继承、分集识别。
- **后台**：内嵌详情抽屉（播放/版本/挂载）、查缺补漏工作台（未关联 MDCNG 条目只展示不自动建任务）、MDCNG 单条闭环（刮削/重启/加入刮削队列）、媒体库实时监控面板（inotify watch 数、失败重试、事件计数，10 秒刷新）。
- **独立索引库**：本地 SQLite 索引（`mma_catalog.db`），媒体库扫描队列串行化 + 分批提交，后台连续添加多个媒体库不再卡顿；首页/搜索/详情/播放/进度/收藏全部本地化。
- **继续播放与浏览记录**：关闭播放器保留进度并刷新首页继续播放栏；后台「浏览记录」页统计浏览影片、今日播放、进行中与最近播放列表。
- **入库通知**：后端 `/admin` 设置通知开关、TG Token / Chat ID / 代理，支持测试发送与 Emby 通知配置导入；前端不展示通知 UI。
- **后台配置**：`/admin#/settings` 可配置 MDCNG 连接（API/DB/配置/演员图）与功能开关，保存后即时生效。
- **库页 / 详情页**：卡片点开详情（背景图、海报、元信息、标签、简介、多版本列表），参考 Emby 样式；版本与剧集横排展示。
- **多版本**：同目录多个视频/strm 文件自动识别为不同版本（如 `1080p`、`LTX`、`4K`），播放器底部下拉切换，详情页也可选。
- **SMB 路径**：媒体库路径支持 `smb://用户:密码@主机[:端口]/共享/子目录` 或 `\\主机\共享\子目录`，按需自动挂载 CIFS（需 `cifs-utils` 与 `SYS_ADMIN`，Docker 已内置），凭据也可放 `mma.yaml` 的 `integrations.smb.user` / `pass` / `domain`（或环境变量 `MMA_SMB_USER` / `MMA_SMB_PASS` / `MMA_SMB_DOMAIN`）。
- **外挂字幕**：自动发现视频同目录的 `.srt/.ass/.ssa/.vtt` 字幕（GBK 自动转 UTF-8，统一转 WebVTT），播放条加字幕下拉可切换；详情页有外挂字幕的版本标签尾部显示「外挂字幕」徽标。
- **播放器**：单播放页（alist 风格，顶部只显示标题），三引擎 ArtPlayer / DPlayer / 原生 video；同系列/同库下拉、自动下一页、倍速、全屏、复制直链。
- **脱 Emby**：Emby 服务端离线时自动直读 `.strm` URL 或本地文件（`/api/local/stream` 支持 Range 拖进度），元数据/海报读本地 `nfo/poster`。
- **文件夹库**：完全不需要 Emby，扫目录里含视频的文件夹，读 `.nfo` 标题/简介/演员/标签与 `poster/fanart` 图，可直接播放与看详情。
- **空状态**：无数据库/无媒体库时服务照常启动，首页给出 3 步引导，设置页展示运行信息。
- **搜索与索引**：SQLite 索引库 + FTS5 全文搜索，启动时自动修复/重建索引；后台统计与搜索走本地索引。
- **实时监控**：fsnotify 监控各媒体库根目录，新目录自动补 watch；watch 失败每 20 秒重试，状态通过 `/api/catalog/watch/status` 暴露并在后台显示。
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

- 支持服务端登录：同时设置 `MMA_AUTH_USER` 和 `MMA_AUTH_PASS` 后，`/api/*` 与 `/admin` 需要登录（Cookie `mma_session`，30 天）；前端登录门通过 `/api/me` 校验。未设置时保持旧行为，仍建议只在内网使用。
- `/api/local/stream` 只允许读取媒体库根目录下的文件（realpath 校验）。
- `/api/emby/media` 媒体代理按白名单放行上游主机：115/CDN、PS 同主机、本机/回环地址；`MMA_PROXY_ALLOW=host1,host2` 可追加；`.strm` 302 地址只允许 PS 主机或本机 8080 的 `/api/strm302/`。
- `/api/emby/stream` 改为服务端代理上游流，客户端只拿到 `id/msid`，Emby token 不再下发；支持 `Range` 拖动。
- 文件浏览接口对路径做 `filepath.Clean`，禁止 `..` 路径穿越。
- HTTP 服务设置 `ReadHeaderTimeout` 10 秒、`IdleTimeout` 120 秒。
- 看板对 MDCNG 数据库、Emby 数据库只读（SQLite `mode=ro`）。

## 七、更新日志

### v1.01.15

- **实时监控按钮开关**：`/admin` → 设置 → 功能开关新增「实时监控」状态与「开启实时监控 / 关闭实时监控」按钮；MMA 媒体库页的实时监控卡片也加了「开启监控 / 关闭监控」按钮，点击即时启停，无需改环境变量或重启。
- **开关持久化**：按钮状态写入系统配置 `catalog_watch`，重启后保持；优先级为系统配置 > 环境变量 `MMA_CATALOG_WATCH` > 默认开启。
- **运行状态接口**：`/api/capabilities` 返回 `watch_enabled`；`/api/catalog/watch/status` 启停后实时反映 `enabled / roots / watches`。

### v1.01.14

- **后台可配置路径映射**：`/admin` → 设置 → 路径映射，按行填写 `容器内路径=实际路径`（例如 `/av1/=/媒体库/`），保存后即时生效，无需重启。
- **后台可配置存储空间**：同一面板可修改顶栏存储空间显示（`名称=路径`，分号分隔）。
- **修复容器挂载路径与默认映射不一致时路径下为空**：保留 `/媒体库` 挂载时，在设置页把 `/av1/` 映射到 `/媒体库/` 即可在文件浏览器里看到内容。

### v1.01.13

- **剧集按整部聚合**：带 `tvshow.nfo` 的剧集目录（`Season N` / `Specials`）聚合为单个剧集条目，不再按集拆成多条；重索引时先清理旧条目文件，修复新增集被旧 `host_path` 顶掉的问题。
- **分集识别增强**：支持 `SxxExx`、`E02`、`第N集` 以及纯数字/带后缀的宽松文件名（如 `116(洗)`、`130【4K】`）；少量特殊文件不会让整部剧退化为版本模式。
- **季号与排序修正**：季号以所在季目录为准，`Specials` 排最后并显示为“特别篇”；修复多季剧集顺序错乱和“雪中悍刀行只显示一集”。
- **Emby 风格三层剧集界面**：剧集详情 → 季 → 单集，三层共用一次详情接口数据；剧集详情显示“当前集”“尚未观看”和季列表。
- **键盘逐层返回**：剧集单集页按 Backspace 回季页，季页回剧集详情，详情回首页；普通影片详情直接回首页，输入框内不拦截。
- **单集粒度已看 / 收藏 / 播放进度**：新增 `media_user` 表按单集保存状态；详情接口每个版本返回 `file_id/favorite/played/progress_ms/duration_ms/progress_pct`；`/api/emby/action` 支持 `file_id`；单集进度按文件记录，看完自动标已看，整剧 `played` 由全部集已看推导。
- **单集状态前端**：首页集卡片、季页每行、单集页都有 ✓ 已看 / ♥ 收藏按钮；“尚未观看”只显示未看集并显示剩余数量；未看完显示进度条，单集页播放按钮显示“继续播放 N%”。

### v1.01.12

- **后台不再被启动任务卡死**：gaps 启动预热默认关闭（`MMA_GAPS_WARM=1` 可重新开启），demo/单实例可通过 `MMA_CATALOG_WATCH=0` 跳过启动时 18 万级 inotify watch 注册。
- **后台首屏改为并行加载**：`/admin` 先渲染当前页面，`/api/config`、`/api/stats` 后台补；MMA 媒体库页的概览、监控状态、列表并行请求，概览/监控接口加 15 秒超时，单个接口慢不再让三个区域一起停在“加载中”。
- **任务列表不再重复全表 count**：`/api/tasks`、`/api/ids` 在无条件搜索时复用 `/api/stats` 的 5 分钟缓存总数；`/api/config` 的任务总数同样走缓存，减少对 1.1GB `task` 表的扫描。
- **部署**：停止并移除旧 9212 生产实例，后续只维护 9216 demo。

### v1.01.11

- **库详情页统一 Emby 卡片**：库页只用 Emby 风格（海报 + 下方文字），移除首页卡片样式切换条。
- **卡片信息重排**：第一行番号 + 标题固定单行，番号加粗放大；第二行居中显示发行日期（`YYYY-MM-DD`，缺失回退年份，再缺显示 `—`）。
- **后台可配置显示字段**：`/admin` → 设置 → 库页卡片显示，可勾选番号 / 标题 / 发行日期，保存后刷新前台生效。
- **接口补充日期字段**：`/api/emby/items` 增加 `premiere` 与 `year`，`/api/capabilities` 增加 `lib_card_fields`。

### v1.01.10

- **查缺补漏切页不再反复加载**：统计/MDC 索引改为 stale-while-revalidate，有旧快照立即返回，过期只在后台单飞刷新；缓存 TTL 从 60 秒提升到 10 分钟。
- **启动预热**：catalog 可用后后台预热 gaps 快照，首次打开查缺补漏页通常无需等待。
- **手动刷新不卡页面**：`/api/gaps/stats?refresh=1` 立即返回旧数据并标记 `refreshing`，前端显示“后台刷新中…”并轮询，完成后自动更新统计和列表。
- **列表请求不再重写 MDC 表**：`mdc_rel/mdc_num` 同步移到后台构建流程，列表查询不再触发全量重建；MDC 状态筛选结果缓存 5 分钟。
- **前端切页保留数据**：查缺补漏页切走再切回先显示上次统计和列表，再后台刷新；stats 与 items 并行请求；MDC 无筛选条件下直接用快照总数，任务失败为空时直接返回。
- **性能**：9216 实测 stats 0.7ms，未关联 MDC 列表首次 0.16s、缓存后 2ms，已关联列表首次 0.96s、缓存后 2ms。

### v1.01.9

- **多番号拆分**：同目录内不同番号（如 `118JNT-001`、`118JNT-002`）不再合并成一个条目的多个版本，按 NFO/文件名番号拆成独立条目；同番号多版本（`AOZ-325` / `005AOZ-325` / `AOZ-325-4K`）仍合并显示。旧索引库首次启动自动迁移一次（`split_numbers_v1`），无需全库重扫。
- **无番号多文件**：短剧分集等无番号的多文件目录按文件拆分显示（`S01E01`、`S01E02` 等各自独立）。
- **保存媒体库卡顿修复**：`catalogWatchSync` 改为只增量增删变化的根目录，不再每次保存都遍历全部 watch；`POST /api/libs` 从 8s+ 降到毫秒级。
- **迁移稳定性**：拆分迁移事务与 `catalogWriteMu` 同生命周期，避免与文件监听线程交叉死锁；迁移按批次提交，失败/中断后可幂等续跑。
- **修复未启用登录时接口全部 401**：未设置 `MMA_AUTH_USER` / `MMA_AUTH_PASS` 时跳过鉴权中间件，`/api/me` 返回 `auth:false`，前端直接进入；Docker 默认配置可正常打开。

### v1.01.8

- **启动性能**：本地索引库建好后，重启不再重复全盘扫描；仅首次启动扫描一次，运行期由 watcher 增量处理。需要强制重扫时设置 `MMA_CATALOG_SCAN_ON_START=1` 或调用 `/api/catalog/rescan?full=1`。
- **查缺补漏批量重刮**：新增批量重刮任务（最多 2 并发、支持 dry-run、同条件防重复、任务结束自动重扫条目）；未关联 MDCNG 的条目始终跳过。
- **性能**：gaps 查询改走 `idx_status`，`/api/gaps/stats`、`/api/gaps/items`、首页 Hero 恢复秒级；`/api/stats` 合并 task 表扫描并增加 5 分钟缓存/磁盘快照/单飞刷新。
- **修复**：P2 批量状态判断中 `mdc_status=-1` 被误判为“处理中”的问题（`intval` 增加 `int`/`int32` 支持）；`/api/overview` 磁盘配置支持 `MMA_DISKS`。

### v1.01.7

- **安全**：新增服务端登录鉴权（`/api/login`、`/api/me`、`/api/logout`、`/admin` 登录页、API 401 拦截）；Emby 流改服务端代理；修复 `fs/list` 路径穿越；收紧媒体代理 SSRF 白名单；增加 HTTP 超时。
- **实时监控**：watch 失败记录与 20 秒自动重试、`/api/catalog/watch/status` 状态接口、媒体库配置变更时动态增删 watch、后台「实时监控」面板。
- **媒体库体验**：收藏页、ffmpeg 转码兜底、外部播放器、多版本/剧集横排、分集识别、媒体库拖动排序、继续播放已看、洋马库/Season 扫描、后台内嵌详情抽屉。
- **P1 工作台**：MDCNG 单条闭环（刮削/重启/加入刮削队列）、查缺补漏工作台（未关联 MDCNG 的条目只展示不自动建任务）。
- **性能与搜索**：切库性能优化、本地索引缓存、FTS5 全文索引修复与自动重建、后台统计优化。
- **修复**：FTS 索引缺失导致前端搜不到条目；部分库扫描后首页不显示；字幕误标重建。

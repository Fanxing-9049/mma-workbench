# Changelog

版本号规则：`V<主>.<次>.<补>`，补位只允许 1–9 一位数字；补位满 9 后进位（如 `V1.02.9` → `V1.03.0`）。

## V1.03.4 — 2026-12-24

多段影片按分段卡片展示，修复详情页首开慢与分段海报。

- 多段影片不再误判为剧集：`episode_mode=false`、`part_mode=true`，版本标签原样显示 `cd1`/`cd2`/`cd3`/`cd4`，不再出现 `S01E27`/第27集
- 分段海报：`/api/emby/poster?...&fid=` 优先读取同目录同名的 `<文件>-poster.jpg`，卡片按分段展示各自封面
- 详情页首开优化：详情与剧照并行请求，先渲染详情，剧照到达后再补图集
- 剧集/分段卡片恢复横向卡片布局，标题与副标题使用分段标签
- 发布通知改用统一的 release bot（@fanxingART_bot）发送到发布群

## V1.03.3 — 2026-12-23

单条缺失元数据刮削三阶段 + 分集剧照，并合入 MDC 缓存修复。

- TMDB 通用刮削（仅正经库）：详情弹窗/查缺补漏工作台支持单条补全缺失简介、年份、类型、演员与海报/背景图，结果只存 MMA，不覆盖现有元数据，不写媒体目录
- 查缺补漏工作台新增「缺分集简介」统计与筛选；扫描时索引分集 NFO 的标题/简介，详情接口优先读索引
- 分集简介手动补全：详情/工作台可单条或批量用 TMDB 分集数据补标题/简介，本地 NFO 优先，只补空字段
- 整剧 TMDB 手动批量补全：缺海报/缺简介/缺任一筛选下可批量处理，最多 2 并发，跳过 MDC 库
- 分集剧照：TMDB 分集 still 下载到 MMA 图片目录，本地分集图优先；`/api/emby/epthumb` 自动回退到 TMDB 剧照
- 合并李慕婉交付：`mdc_add` 后清理缺项缓存；MDC 索引首次构建时并发请求等待构建完成，不再返回空索引

## V1.03.2 — 2026-12-22

剧集缩略图优先用本地刮削图，剧集横排加左右箭头。

- `/api/emby/epthumb` 先找媒体文件旁已刮削的 `<文件名>-thumb.jpg`（兼容 `.jpg/-poster/-still`、大小写不敏感），没有才用 ffmpeg 抽帧；切集不再每张等 5–7 秒
- 剧集首页/单集页的横排（当前集、全部剧集、更多来自）改为与首页轮播一致的左右箭头滑动

## V1.03.1 — 2026-12-22

修复多分段影片剧集卡片仍显示共用海报的问题。

- 剧集模式优先使用每集抽帧缩略图（`/api/emby/epthumb`）；同目录共用的 `poster_scope=version` 海报降为后备
- 修复 `seriesThumb` 判定顺序导致 5 集全部显示同一张封面图

## V1.03.0 — 2026-12-22

多分段影片按剧集模式展示，每集带缩略图。

- 多分段影片（`cd1`/`cd2`、`Part N`、`Disc N`、`PT N`）自动进入剧集模式：不再显示为多个「默认版本」，而是按集排序的剧集卡片
- 剧集卡片每集显示独立缩略图：新增 `GET /api/emby/epthumb?id=&fid=`，首次访问时用 ffmpeg 抽帧生成并缓存（`data_dir/shots/{pub}_f{fid}.jpg`），支持 strm
- 季页、当前集、播放器剧集徽标统一使用每集缩略图；存在单版本海报时仍优先使用
- 分段文件与非分段文件混放、或分段号重复时保持版本模式，不误判

## V1.02.9 — 2026-12-22

播放链路性能优化（P0/P1/P2）。

### P0 直连与热路径
- `libraryOfStrmURL` 改为 `media_file.strm_url` 索引单条 SQL，播放 Range 热路径不再重建 20 万行全表索引（原 0.57s）
- folder 库 `.strm` 新增 `/api/lib/stream`：UA 可直接取 115 CDN 时 302 直连，否则自动走服务端代理；`/api/stream` 同样按 UA 选择直连/代理
- `/api/emby/media` 响应改 `Cache-Control: private, max-age=300`，回看/拖动复用已取 Range
- `strm_url` 回填改启动后台执行，不阻塞服务启动

### P1 探测与转码
- `.strm` 播放信息补编码探测，返回真实 `codec/acodec/container`（`mp4`/`mkv`）
- Web 端转码改 HLS 分片：新增 `/api/hls/master.m3u8`、`/api/hls/segment`（1s 首段 + 2s MPEG-TS），前端接入 `hls.js`，支持拖动/续播
- HLS 单次 ffmpeg 限 `-t 120`，播放器暂停/关闭后不会在后台整片转码 4K
- 修复 ArtPlayer 非 HLS 场景 `option.type` 为 `undefined` 导致无法起播

### P2 启动与续播
- 直读续播改用媒体片段 `#t=`，首个 Range 请求直接落在续播位置
- 视频代理拆出独立 `mediaClient`，与控制面请求隔离

## V1.02.8 — 2026-12-22

详情页多剧照 + 横向海报适配。

### 剧照
- 详情页背景改为 Emby 风格自动轮播：backdrop/剧照 6 秒淡入淡出 + 圆点指示
- 本地剧照不足 4 张时自动从视频抽帧补齐（20/40/60/80% 位置，ffmpeg 抽帧缓存到 `data_dir/shots`，并发上限 2）
- 剧照扫描支持 `extrafanart/backdrops/stills/screenshots/extrathumbs/thumbs` 子目录，按内容去重；剧集条目只取剧集根目录剧照，不再混入每集缩略图
- 剧集详情页（首页/季/集）同样带剧照画廊，电影/剧集/详情弹窗统一点击放大

### 海报适配
- 详情页海报按真实宽高比自动适配：宽高比 ≥ 1.15 切换为 16:10 横向宽卡，竖版海报保持原样
- 电影详情页、剧集首页/季页、详情弹窗三处同步适配

### 修复
- 首页上下跳动：SSE 入库事件限流为最多 15 秒一次，首页改为原地刷新各轮播轨道（不重建整页、不塌成“加载中”占位），并保持滚动位置；hero 区初始占位避免布局跳动
- 详情页剧照无法向右滑动：剧照条新增左右箭头、鼠标拖拽、竖向滚轮转横向，滚动条改为可见细条；点击放大与拖拽区分

## V1.02.6 — 2026-12-22

前端横向海报自动识别 + 重构阶段 2 收口。

### 前端
- 海报卡片自动识别横向封面：图片加载后按 `naturalWidth / naturalHeight >= 1.15` 给卡片加 `landscape` 类（`web/viewer/src/posterorient.ts`，捕获阶段监听 `load`，覆盖懒加载与重渲染）
- 横向卡片在网格里跨两列、封面切 16:9 并居中偏上裁切（`.lgrid .lcard.landscape`、`.rimg` 规则），洋马库这类横向海报不再被裁成竖卡
- 首页横滑 rail 的 `.rpost.landscape` 沿用原 352px 宽规则

### 重构阶段 2（内部结构，对外 API 不变）
- 拆出 `internal/mdc`、`internal/notify`、`internal/userdata` 包；server 侧保留薄转发/别名
- 路由改分发表（GET 两段 + POST 表），`routes.go` 与 `emby_compat.go` 按领域拆分文件
- 缓存/锁收拢为结构体：`embyListCache`、`homeCache`、`embySessionStore`、`itemsC`、`versionCache`/`scanCache`/`cdnCache`、`overviewCache`/`mdcDirsCache`/`mdcItemCache`/`strmIndexCache`/`folderStrmCache`（零值可用、方法封装锁）

## V1.02.5 — 2026-12-21

阶段 4：大库扫描 / watcher / 播放器体验。

### watcher 与扫描基准
- `catalog_watch.go`：同一批 fsnotify 事件先归并目标目录（祖先目录覆盖后代）再统一重扫，避免逐文件重扫造成的 watcher 风暴
- `strm_url` 回填改为分批更新（`backfillStrmURLs`），大库启动后回填不再一次性长事务
- 新增回归与基准测试：`TestCatalogWatchTargetsCoalesce`、`TestBackfillStrmURLsBatched`、`TestCatalogLargeLibraryScanBaseline`（300 部 / 1200 集 → items=302 files=1203，扫描 2.912s）

### 播放器
- 新增「重试」按钮（`#aRetry`）：按当前进度重新挂载播放器，转码状态下重试走转码流，本地直读标记保留
- 播放错误提示细化：按 `MediaError.code` 显示中文原因（中断/网络/解码/格式不支持 + 错误码），失败时页脚给出「重试 / 切换播放器 / 外部播放」指引
- 恢复流程保持：首次错误从当前进度重试 → 仍失败自动切 ffmpeg 转码 → 转码仍失败展示错误原因
- 新增 `scripts/playback-longrun.sh BASE_URL USER PASS ITEM_ID SECONDS`：真实拉流长测，同时每 10s 采样 `/healthz` 与服务 RSS，输出帧数、耗时、错误行数、内存区间

### 单集粒度与 MDCNG
- 回归测试 `TestEmbyActionSingleEpisodeFileID`：`/api/emby/action` 带 `file_id` 只改单集，整剧 `played` 由全部集推导
- 回归测试 `TestMdcUnlinkedItemState`：未关联 MDCNG 的条目固定返回 `mdc_state=unlinked` 且不携带 `mdc_id`，批量重刮跳过未关联条目

## V1.02.4 — 2026-12-20

阶段 3：CI/CD 与发布自动化。

### GitHub Actions
- `CI`：push/PR 到 `main`、`refactor/v2` 自动执行 `go vet`、`go test -count=1 ./...`（`CGO_ENABLED=0`）、`go build`，以及前端 `npm ci` + `tsc --noEmit` + `npm run build`，并校验 `internal/web/dist` 与源码一致
- `Release`：推送 `v*` tag 自动构建并推送多架构（amd64/arm64）镜像到 `ghcr.io/fanxing-9049/mma-workbench`（版本号 + `latest`），创建/更新 GitHub Release 并附源码 tarball；支持 `workflow_dispatch` 重发指定 tag

### 发布自动化
- 新增 `scripts/release.sh <version>`：校验版本号与 CHANGELOG 小节 → bump `config.go` → vet/test/build → `docker build` → commit/tag → 源码 tarball → push 分支+tag → GitHub Release → TG 群通知；支持 `--skip-test`、`--skip-docker`、`--no-push`、`--no-tg`

### 分支
- `refactor/v2` 合入 `main`（fast-forward），默认分支即 v2 代码

## V1.02.3 — 2026-12-20

阶段 2：真实 Emby 客户端（Emby Web 4.9.5.0）联调修复。

### 列表性能
- `embyItems` 先排序轻量行、只为当前页物化 DTO（原先每行 DTO 触发 2 次 SQL）
- 不支持的条目类型（BoxSet/Playlist 等）直接返回空页，不再扫库
- `embyQueryRows` 加缓存与 singleflight：`Views` 12–32s → 1.1s（二次 0s），`Items/Latest` 1–2min → 首次 ~3–7s，`Series` 0.13s

### Emby Web 播放与状态
- 所有条目 DTO（电影/剧集/季/系列/列表）补 `DateCreated`（缺字段导致 Emby Web 详情页 `RangeError: Invalid time value`，播放弹「播放错误」）
- 会话跟踪：`POST /emby/Sessions/Playing|Progress|Stopped` 记录活跃会话（兼容 Emby Web 把设备信息放在 query 参数），`GET /emby/Sessions` 返回真实 `NowPlayingItem`/`PlayState`
- `GET /api/features` 与 `POST` 对齐，返回能力信息

### 回归测试
- 新增 `TestEmbyCompatPagingAndUnsupportedTypes`、`TestEmbyCompatItemDateCreatedAndSessions`

## V1.02.2 — 2026-12-20

阶段 1：稳定性与可观测性收尾。

### 日志与排查
- 标准日志同时落盘到 `<data_dir>/mma.log`（0600，10MB 轮转，保留 1 份 `.1` 备份），不再依赖 journal
- 慢请求日志：耗时超过 1s 的请求记 `[slow] METHOD PATH STATUS DURATION`（含鉴权中间件拦截的响应）
- `/api/config` 的磁盘用量探测：每个挂载点 `statfs` 2s 超时（挂载点卡死不再拖垮接口），整体结果缓存 15s（有错误时 3s）

### Webhook
- 入站 Token 支持清除：`POST /api/system-config` 带 `webhook_inbound_token_clear: "1"`，面板加「清除已设置的 Token」勾选
- 同事件静默窗口 `system.webhook_silence_sec`（默认 60s，`0` 关闭）：窗口内相同 category+action+message 只进事件环/SSE 一次，防止高频 404 刷空最近事件；面板可配置
- 批量重试失败：`POST /api/webhook/retry {"failed":true,"limit":20}`（最多 50），面板加「重试失败」按钮
- 投递日志导出 CSV：`GET /api/webhook/log?...&format=csv`（最多 5000 行，受现有过滤条件约束），面板加「导出 CSV」按钮
- 投递日志面板分页（上一页/下一页 + 第 N/M 页 · 共 T 条）

### 前端构建
- `web` 构建前自动执行 `tsc --noEmit` 类型检查（viewer + admin），`npm run typecheck` 可单独运行

## V1.02.1 — 2026-12-20

基于 `v1.01.15` 的 v2 重构线首个发布版（`refactor/v2`，112 个提交）。

### 安全与鉴权
- 修复 `/img` 越权访问、媒体代理 SSRF（校验 `strm_url`、私网限制）、CORS 与转码并发限制
- 新增 RBAC 角色权限与首次登录强制改密 `must_change_pw`（`POST /api/me/password`）
- 登录限速、会话持久化（0600）、审计日志镜像到事件流

### Emby 兼容
- 补齐 Counts / Genres / Filters / VirtualFolders / DisplayPreferences / Subtitles / Recommendations / Similar / Persons / Search Hints
- Movie/Episode UserData 实时读单集进度与收藏；`Sessions`、`NextUp`、`Playing/Ping`、`GroupingOptions`
- `emby_access.log` 记录 >=400 请求（不含 query/token）；Emby 上游错误接入事件流

### 播放器与前端
- 修复播放器关闭/出错后残留声音、后台仍显示播放中、重载后状态不一致（ArtPlayer 自动重连关闭 + 统一 destroy）
- 首页横排全部加载、播放后刷新首页、后台播放器全屏与 Esc 处理
- 前端拆分为 viewer / admin 双 Vite+TS 工程，共享 `web/shared`
- 后台新增浏览记录页、首页「继续播放」固定在「最新入库」上方

### Webhook 与事件流
- 统一事件出口（内存环 + SSE + 签名 Webhook 投递），失败重试 3 次，`webhook_delivery` 表（保留 1000 条，含 payload）
- `mma.yaml` 顶层 `webhooks:` 配置；管理端 Webhook 面板（端点、密钥、事件过滤、级别、测试）
- MDC 任务失败轮询（`mdc.task.failed`）、Emby 上游/API/访问错误事件、入站事件接口
- 投递日志检索（level/category/action/ok/q/since/until/offset）、事件搜索、单条手动重发

### 性能与工程
- `media_file.strm_url` 列 + 回填，`folderStrmURLAllowed` 缓存，减少大库扫描与播放查询开销
- 61 个后端测试；`go vet` / `CGO_ENABLED=0 go test ./...` 通过；Docker 多阶段构建验证

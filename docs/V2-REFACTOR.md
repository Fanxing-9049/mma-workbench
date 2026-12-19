# MMA v2 重构基线

## 当前状态

- 分支：`refactor/v2`
- 来源：早期 Go 重构包 `mma-go.zip`（`1.0.0-go`，2026-12-15）
- 功能参考：`mma-1.0.0` 的 `v1.01.15`（commit `023e941`）
- 版本线：v2 开发期使用独立版本线，不覆盖现有 `v1.01.15` 标签

## Phase 0 已完成

- 导入 `cmd/mma` + `internal/server` + `internal/web` 骨架
- 保留 `pc-client/`，不提交 `node_modules`、`dist/`、二进制
- `go vet ./...` 通过
- `go test -count=1 ./...` 通过（28 个测试）
- `go build ./cmd/mma` 通过
- 现有 `mma-1.0.0` 和 9216 demo 未改动

## Phase 1 已完成

- 新增 `internal/config`：YAML 配置、默认值、环境变量覆盖、相对路径解析、`--init-config` 示例
- `cmd/mma` 支持 `--config` / `--init-config`，健康检查改为 `/healthz`
- `internal/server` 增加登录/会话持久化/鉴权中间件：`/api/login`、`/api/me`、`/api/logout`
- 会话写入 `<data_dir>/mma_sessions.json`（0600），重启后保持登录
- `configStore` 支持 YAML（原子写入 0600）并兼容 JSON
- 清理私有默认路径和 Dockerfile 写死 ENV；示例配置不含任何本机路径
- 新增配置与鉴权测试

## Phase 2 已完成

- 新增 `internal/server/catalog.go` / `catalog_scan.go` / `catalog_watch.go` / `events.go`
- SQLite catalog 索引：`library` / `item` / `media_file` / `subtitle` / `artwork` / `item_fts`，扫描 upsert、消失项软删除
- FTS5 优先 `trigram`，不可用时回退默认 tokenizer
- fsnotify 目录 watcher：新增/删除/重命名增量重扫，目录删除软删除子树；支持后台开关并写回 YAML
- SSE `eventHub` 非阻塞广播，`/api/events` 推送 `scan` / `item` 事件
- 端点：`/api/events`、`/api/catalog/status`、`/api/catalog/watch/status`、`/api/catalog/watch`、`/api/catalog/rescan`、`/api/catalog/items`
- 新增 `catalog_test.go`：扫描/搜索/删除、watcher 开关与删除目录、eventHub 广播
- 实跑验证：登录、扫描、搜索、SSE 事件、watch 开关写回 YAML、GET rescan 全部通过

## Phase 3 已完成

- 新增 `catalog_media.go`：目录详情/播放/播放列表、首页 continue/hero/latest/favorites、播放历史、剧集排序、`/api/stream` 302 播放
- 新增 `subtitle.go`：字幕发现、语言/标签识别、转 VTT、`/api/catalog/subtitle`、`/api/subtitle`
- 新增 `transcode.go`：ffprobe 探测、按需 H.264/AAC 转码 `/api/transcode`
- 新增 `systemconfig.go`：`/api/system-config`、`/api/disks`、`/api/mdc/job`、`/api/libs/reorder`
- 新增 `gaps.go`：`/api/gaps/stats`、`/api/gaps/items`、`/api/gaps/batch/restart`、`/api/gaps/batch/status`（只读 MDC 索引，未关联不建任务）
- 通知：`/api/notifications`、`/api/notify/log|test|import-emby`，新条目通知入库与 TG 推送
- 补齐 `/admin` 后台页（先复用 v1 `admin.html`，Phase 4 再拆 Vite）
- 修复 watcher 在目录新增时通知写入自锁；items 缓存加入 generation 防并发旧值；`lib_stat` 更新后再次失效缓存
- `go vet` / `go test -count=1 ./...` / `go build` 通过
- 19333 临时实例实跑：`/admin` 200、catalog/status、gaps/stats|items、disks、system-config、notifications、favorites、play/history、home/continue、home/hero 均 200

## Phase 4 已完成

- 前端拆成两个独立 Vite + TypeScript 工程：`web/viewer`（前台，base `/`）与 `web/admin`（后台，base `/admin/`）
- 原 `mma.html` / `admin.html` 的样式与脚本迁入 `src/styles.css`、`src/legacy.ts`，入口 `src/main.ts`；后续按页面继续拆模块
- 构建产物输出到 `internal/web/dist/{viewer,admin}`，Go 通过 `embed` 内置
- Go 路由：`/` 服务 viewer 构建产物，`/admin` 服务 admin 构建产物，`/assets/*` 与 `/admin/assets/*` 服务哈希静态资源；旧 `internal/web/assets/*.html` 保留作回退
- `Makefile` 增加 `web` 目标（`npm ci && npm run build`），`build` 依赖前端构建；Dockerfile 增加 Node 构建阶段
- 验证：`npm run build` 通过；`go vet` / `go test -count=1 ./...` 通过；19334 临时实例 `/`、`/admin`、`/assets/*`、`/admin/assets/*`、`/static/artplayer.js` 全部 200；浏览器登录后前台卡片 2 张、后台 9 个导航项正常渲染

## Phase 5 已完成（双跑验收 + 切换 9216）

- 用 9216 的真实配置与 `mma_catalog.db` 副本起 19335 临时实例，与 9216 双跑对比
- 发现并修复：
  - `source: local` 媒体库被 `cleanLib` 拒绝，31 个本地库全部丢失 → 兼容 `local`，并按本地库处理路径/扫描/播放白名单
  - `/api/emby/overview` 未走 catalog 统计，返回 0 → catalog 可用时直接返回 `Catalog.overview()`，与 v1 一致（189,882）
  - `/api/capabilities` 缺 `libraries_local`、`watch_enabled` → 补齐
  - 前台仍是旧骨架页面（缺继续播放/剧集/单集/收藏/搜索等 v1 功能）→ 从 v1 `mma_standalone.html` 抽取完整样式与脚本到 `web/viewer`，Vite 重建
  - 补回 `/sw.js`、`/manifest.webmanifest`、`icon-192/512`、`apple-touch-icon.png` 路由与资源
- 双跑结果：`/api/stats`、`/api/gaps/stats`、`/api/gaps/items`、`/api/home/*`、`/api/favorites`、`/api/play/history`、`/api/catalog/items`、`/api/emby/detail`、`/api/emby/play` 的条数/字段与 v1 一致
- 切换：备份 v1 二进制为 `/vol1/hermes/tools/mma-go-standalone.v1.01.15.bak`，部署 v2 二进制并重启 `mma-9216`（同一 `mma.yaml`）

## Phase 6 前端模块化（进行中）

- 新增 `web/shared/src`：`dom.ts`（$）、`format.ts`（esc/fmt*）、`api.ts`（带 timeout 的统一请求）、`toast.ts`，viewer/admin 共用
- 后台 `web/admin/src/gaps.ts`：将查缺补漏工作台（状态、统计、批量重刮、任务轮询、列表渲染）从 `legacy.ts` 抽出为独立模块；通过 `initGaps({ currentPage, ensureLibs, getLibs, openDetail })` 注入外部依赖，避免与 `legacy.ts` 循环依赖
- 验证：`npm run build`、`tsc --noEmit` 通过；19335 临时实例后台 `/admin` → 查缺补漏页正常加载 31 行条目与统计
- 后台继续拆出 `tasks.ts`（刮削记录：筛选/分页/批量操作/轮询，导出 `T` 状态）、`actresses.ts`（演员管理，顺带修复搜索框未把关键词写入 `A.q` 的问题）、`data.ts`（数据源与 `diskHtml`）；`legacy.ts` 从约 1820 行降到约 1586 行
- 验证：三个页面在 19335 临时实例实测渲染正常，筛选/表格切换/演员搜索无报错
- 后台再拆出 `settings.ts`（设置页：功能开关、路径映射、MDCNG 连接、卡片显示、通知设置、媒体库管理面板与事件绑定）；`legacy.ts` 降到约 1378 行
- 验证：19335 临时实例后台设置页 6 个面板全部正常渲染，无 JS 报错
- 后台再拆出 `history.ts`（浏览记录）与 `logs.ts`（日志，含级别筛选/任务过滤/分页，状态 `L` 收进模块）；`legacy.ts` 降到约 1305 行
- 验证：19335 临时实例浏览记录 6 条正常，日志列表与 Error 级别筛选正常，无 JS 报错
- 后台再拆出 `emby.ts`（Emby 媒体库页：概览、监控轮询、库筛选、卡片/动作、分页），`legacy.ts` 降到约 1086 行
- 修复 `/api/emby/items` 回归：v2 之前直接走 Emby `library.db`，本地 catalog 模式下返回“未配置 Emby 数据库”；现与 v1 一致，catalog 可用时走 `Catalog.items()`，后台媒体库页恢复 189,882 条与筛选（无源数据 12,458）
- 验证：19335 临时实例后台媒体库页 24 张卡片/页、分页 7,912 页、筛选正常，无 JS 报错
- 后台再拆出 `detail.ts`（内嵌详情弹窗、ArtPlayer 播放器、版本切换、MDC 状态轮询/重刮/添加、`bindPlayer`/`adMdcClass`）；`legacy.ts` 降到约 594 行
- 验证：19335 临时实例后台媒体库页点击条目打开详情弹窗，标题/元数据/版本列表/播放信息正常，Esc 关闭正常，无 JS 报错
- 后台再拆出 `mdc.ts`（MDCNG 总览、横向滚动 rail `startRail`、任务详情弹窗 `mdcTaskHtml`/`openMdcDetail`/`bindMdcDetail`、`MDC_ST`）；`legacy.ts` 降到约 386 行
- 验证：19335 临时实例 MDCNG 总览正常（10 条最近刮削、36 张 rail 卡片），点击行打开任务详情弹窗，关闭正常，无 JS 报错
- 后台再拆出 `libraries.ts`（`ensureLibs`/`saveLibraries`、`libManagerHtml`、媒体库拖拽排序、文件夹选择器 `FM`/`fmLoad`/`openFolderPicker`/`wireFolderPicker`），`LIBS` 状态收进模块并导出 `getLibs`；`legacy.ts` 降到约 188 行
- 验证：19335 临时实例设置页媒体库管理 31 行正常，文件夹选择器可打开（4 个根、27 个目录）并正常关闭，无 JS 报错
- 后台入口拆分为 `shell.ts`（主题、路由/PAGES、顶栏磁盘、动作/统计、SSE 实时刷新）与 `main.ts`（各模块 init 装配与启动），删除 `legacy.ts`
- 验证：19335 临时实例后台 9 个页面全部正常渲染，无 JS 报错
- 前台开始拆模块：新增 `web/viewer/src/player.ts`（`CUR`/`PLAYER`/`PL` 状态、ArtPlayer/DPlayer/原生引擎挂载、字幕/版本/剧集切换、播放进度、详情弹窗、文件夹详情/播放、全屏与外部播放器、`bindPlayer`）；`viewer/src/legacy.ts` 从约 2689 行降到约 2135 行
- 验证：19335 临时实例前台首页正常，影片详情页正常（3 个版本），点击播放弹窗正常加载标题/播放信息，Esc/关闭正常，无 JS 报错
- 新增 `web/viewer/src/series.ts`（约 649 行）：媒体库列表/卡片/滚动加载（`LIBSTATE`/`LIBCACHE`/`libCard`/`libLoadNext`/`libScroll`）、剧集季/集详情与导航（`SERIES_STATE`/`series*`/`renderSeries*`）、`renderMovie`/`renderSearch`/`renderLib`；通过 `initSeries` 注入 capabilities getter、路由读取与播放器打开函数
- `web/viewer/src/legacy.ts` 从约 2135 行降到约 1493 行
- 验证：19335 临时实例前台首页正常；搜索 `aoz` 309 部；影片详情页正常；媒体库 A 页 24,361 部、首屏 60 卡正常；无 JS 报错
- 新增 `web/viewer/src/overview.ts`（约 360 行）：收藏页（`FAVSTATE`/`favCard`/`favLoadNext`/`renderFavorites`）、继续播放列表（`contCard`/`renderContinue`/`updateContinueMore`）、KKB Hero（`renderKkbHero`）、首页 rails 与 `renderOverview`；`initOverview` 注入路由、`ensureLibs`、播放器/文件夹打开、`startRail`
- 修复迁移时 `renderOverview` 内局部 `cardHtml` 被误替换为 `deps.cardHtml` 的问题，rails 卡片恢复为前台海报卡
- `web/viewer/src/legacy.ts` 从约 1493 行降到约 1137 行
- 验证：19335 临时实例首页 Hero 与 rails 正常（21 张卡片），收藏页 3 部、继续播放 1 部正常，无 JS 报错
- 新增 `web/viewer/src/mdc.ts`（约 92 行）：`MDC_TASK`/`MDC_ST`、`mdcTaskHtml`、`openMdcDetail`、`closeMdcDetail`、`bindMdcDetail`；`initMdc` 注入 `doAction`
- `web/viewer/src/legacy.ts` 从约 1137 行降到约 1047 行
- 验证：19335 临时实例 `#/mdc` 页面正常（10 行任务），点击任务打开 `#mdmodal` 详情（标题与 477 字内容正常），关闭正常，无 JS 报错
- 新增 `web/viewer/src/tasks.ts`（约 184 行）：`T` 状态、`STABS`/`FCHIPS`、`renderTasks`/`renderStatusTabs`/`renderChips`/`renderBulk`/`brk`/`versionChips`/`cardHtml`/`tableHtml`/`renderList`/`renderPager`/`loadTasks`；`initTasks` 注入 `getStats`/`loadStats`/`statusClass`/`doAction`，并复用 `mdc.ts` 的 `openMdcDetail`
- 修复迁移时 `T` 状态留在 `legacy.ts` 导致重复声明、页面空白的回归；`T` 已归位到 `tasks.ts` 并从 `legacy.ts` 导入
- `web/viewer/src/legacy.ts` 从约 1047 行降到约 865 行
- 验证：19335 临时实例 `#/tasks` 正常（全部 69,198、处理中 8、已完成 69,190），首屏 30 张卡；点“无封面”筛选后 6 张卡；点卡片打开 MDCNG 详情弹窗正常；无 JS 报错
- 新增 `web/viewer/src/actresses.ts`（约 37 行，`A` 状态、`renderActresses`/`loadActresses`）与 `web/viewer/src/data.ts`（约 21 行，`renderData`，`initData` 注入 `setCfg`/`renderTopDisk`/`diskHtml`）
- `web/viewer/src/legacy.ts` 从约 865 行降到约 809 行
- 验证：19335 临时实例 `#/actresses` 正常（共 34,192 位，首屏列表正常）；`#/data` 正常（存储空间 446.6 GB / 889.7 GB、路径映射表正常）；页面无应用报错
- 新增 `web/viewer/src/settings.ts`（约 60 行）：`CFG_NAMES`、`featPanelHtml`、`renderSettings`；`initSettings` 注入 capabilities/stats 读写、`applyCapabilities`、`currentPage`、`ensureLibs`、`libManagerHtml`、`wireLibManager`、`mdcPages`
- `web/viewer/src/legacy.ts` 从约 809 行降到约 754 行
- 验证：19335 临时实例 `#/settings` 正常渲染运行信息（v1.01.15、配置文件路径）、功能开关、媒体库管理（共 31 个）、添加媒体库，无 JS 报错
- 新增 `web/viewer/src/logs.ts`（约 38 行）：`L` 状态、`renderLogs`、`loadLogs`
- `web/viewer/src/legacy.ts` 从约 754 行降到约 716 行
- 验证：19335 临时实例 `#/logs` 正常，首屏 51 行；点 Error 筛选后返回 Error 级别日志（#98671 等），无 JS 报错
- 前台收口：移除 viewer 中的后台重复页面与导航（Emby 媒体库、MDCNG 总览、刮削记录、演员管理、数据源、设置、日志），删除 viewer 侧 `mdc.ts`/`tasks.ts`/`actresses.ts`/`data.ts`/`settings.ts`/`logs.ts` 副本；旧地址 `#/emby`、`#/mdc`、`#/tasks`、`#/actresses`、`#/data`、`#/settings`、`#/logs` 自动跳转 `/admin#/<page>`；viewer 只保留首页、收藏、继续播放、媒体库、详情/剧集、搜索、播放器
- `web/viewer/src/legacy.ts` 从约 716 行降到约 270 行
- 验证：19335 临时实例前台导航只剩 overview/favorites；`#/settings` → `/admin#/settings`、`#/logs` → `/admin#/logs`、`#/emby` → `/admin#/emby`；前台搜索/详情正常，无 JS 报错
- 前台入口拆分：新增 `web/viewer/src/shell.ts`（状态、PAGES、主题、路由与后台跳转、滚动条、顶栏存储、`ensureLibs`、`startRail`、SSE 实时刷新）与 `web/viewer/src/main.ts`（各模块 init 装配与启动），删除 `legacy.ts`
- 验证：19335 临时实例前台导航 `overview`/`favorites` 正常，首页与收藏页正常，`#/settings` → `/admin#/settings`，无 JS 报错
- 部署到 9216：将最新 v2 二进制安装为 `/vol1/hermes/tools/mma-go-standalone`，Phase 5 二进制备份为 `/vol1/hermes/tools/mma-go-standalone.phase5.bak`；重启 `mma-9216` 后 `/healthz` 正常，前后台页面实测通过
- 未发布新版本，9216 暂未重新部署本步改动

## 基线差距

| 项目 | v2 基线包 | v1.01.15 参考 |
|---|---|---|
| Go 代码 | 约 7,496 行 | 约 15,387 行 |
| HTTP 路由 | 38 | 76 |
| 前端 | 单个 `internal/web/assets/mma.html`（1,880 行） | `app/mma.html` 3,852 行 + `go/admin.html` 2,555 行 |
| 配置 | JSON + 环境变量 | `mma.yaml` + 环境变量 + 持久化 |
| 鉴权 | 无 | 登录、会话、持久化 |
| 索引 | 无本地 catalog 库 | `mma_catalog.db`、FTS、SSE、watcher |

## 迁移原则

1. 旧 `mma-1.0.0` 作为行为基线，不直接删除。
2. 新功能按垂直切片迁入，不把全部逻辑堆进 `internal/server`。
3. 每迁一块补 API 契约测试，再拆子包。
4. 过渡期保持 `/api/*` 路径和响应字段兼容。
5. 前端独立构建，Go 只提供 API 和静态产物。
6. 所有测试只用临时库/mock，不碰真实媒体库。

## 后续阶段

- Phase 1：YAML 配置、环境变量覆盖、鉴权与会话持久化、默认路径脱敏
- Phase 2：catalog 本地索引、扫描、watcher、SSE
- Phase 3：媒体/播放/字幕/转码、Emby/MDCNG/通知、gaps、首页、后台配置接口
- Phase 4：前端拆成 `web/viewer` + `web/admin`（Vite + TypeScript）
- Phase 5：旧版/新版双跑对比，验证后切换 9216

## 验收修复（2026-12-18）
- 修复开启实时监控卡住：fsnotify 注册改为后台执行，不再在 HTTP 请求里同步遍历全部媒体库；关闭/开启接口返回约 0.1–0.3s
- 修复开启监控后添加媒体库卡住：`refreshWatch` 改为后台增量注册新库根目录
- 修复新增媒体库为空：`POST /api/libs` 只后台扫描新增/改路径的库，不再触发全库重扫；新增库扫描完成后自动出现内容
- 前台空库加载：catalog 扫描完成前自动重试，避免一直显示“这个库没有内容”
- 新增测试 `TestAddLibraryWithWatcherScansOnlyNewLibrary`
- 9216 部署修复版二进制，备份 `/vol1/hermes/tools/mma-go-standalone.phase6.bak`

- 修复新增库海报空白：删除/停用媒体库时清理其 item 的 media_file（host_path 全局唯一会阻塞重叠路径新库）；`scanDirUnchanged` 额外检查 item 是否仍有 media_file；清理 disabled 库的 scan_dir。修复后 `每日更新国产剧` 重扫 79 部，海报接口返回 200

- MDC 标记收口：仅 JAV（R+18/JAV）、洋马（大洋马）、黄果短剧三类库显示“已关联/未关联 MDC”；普通影片/剧集库不再显示 MDC 标记；后台列表、详情、查缺补漏同步按库类型过滤

- 空环境冒烟（临时目录 mma-empty-smoke，端口 19336，未触碰现有 9216 配置）：空 data_dir + 空 libraries + 无 mdc/emby 数据库可启动，`/healthz` 正常、登录正常、前台显示“还没有配置媒体库”引导、后台各页无 JS 报错（MDC 关闭时 mdc/tasks/actresses/logs 自动回到 MMA 媒体库页）；添加 `测试剧`/`A`/`空库` 后扫描出 1/1/0 条，详情与本地流播放 200，海报缺失返回 404 占位；删除库 0.14s、重新添加同路径 0.11s 并重新索引成功。首次添加库耗时约 5.4s（后续添加/删除约 0.1s，一次性初始化/写盘）

- MDC 关联索引预热：catalog ready 后后台扫描 mdc_ng.db 构建 rel/num 索引（实测 1.697s，48976 rel / 59678 num），首次打开番号库列表从 2.575s 降到 0.232s；索引 60s TTL，过期后 stale-while-revalidate 不阻塞页面

- 启动耗时优化：catalog bootstrap 拆出维护任务（cleanupDeletedMedia/ftsEnsure）到 ready 之后后台执行；正常启动只做 sync/scan/stats，实测 181–293ms 就绪（此前冷盘可达 16–25s，主要耗在 604MB 库上的 fts 计数 10.5s 与孤儿清理 4.3s）；fts 版本升级仍同步阻塞以保搜索可用，维护耗时单独日志记录

- 搜索超时修复：长词（≥3 字）的 FTS 查询改为 `FROM item_fts f CROSS JOIN item i ...` 让 FTS5 先出候选行；此前 `i.id in (select rowid from item_fts ...)` 在无 lib 过滤时被 SQLite 规划成扫描全部 17 万 item 并逐行探测 FTS，`q=AGMX-242` 无 lib 实测 8.5s、直查 SQL 超过 60s，修复后 0.005s；`/api/gaps/items` 同步修复（0.007s）

- 停用库清理去重：`syncLibraries` 只处理仍启用、仍有 media_file 或 artwork 的行，已软删且清理过的历史行直接跳过；启动不再反复打印 `cleaned 160 items from disabled libraries`，sync 阶段降到 23ms，历史停用库 artwork 一次性清空

- 已删除条目 artwork 清理：后台 maintenance 增加 `delete from artwork where item_id in (select id from item where deleted_at>0)`，首次清理 44,442 行（耗时约 6s，后台执行不影响启动），freelist 增到 4155 页（约 16MB）；后续启动 cleanup 回到 229ms；文件体积不会自动缩小，需要压缩时需停服 VACUUM

- VACUUM 实测（9216）：停服 22:09:12–22:12:30（约 3m18s），`integrity_check` 前后均 ok，耗时 179s；catalog DB 604MB → 567MB（回收约 37MB），page_count 154484 → 144977，freelist 0；重启 bootstrap 270ms、maintenance 451ms/323ms、MDC 预热 2.333s；A 库列表 0.031s、搜索 AGMX-242 0.009s、详情 0.004s；备份 `mma_catalog.db.pre-vacuum`

## 多用户与权限改造

- Step 0 设计定稿：`docs/MULTIUSER-PERMISSIONS.md`
- 方案：保留 SQLite，采用 RBAC + 媒体库 ACL；内置 `owner` / `admin` / `user`；现有 `user_key` 语义改为 `user.id`
- 本阶段未改业务代码、数据库和 9216 部署；验收通过后进入 Step 1（schema 迁移 + 认证/权限中间件）

## Step 3 catalog 精进（2026-12-19）

- `item` 新增 `series_key`、`season_no`、`episode_no`；`media_file` 新增 `season_no`、`episode_no`。多季目录的 `season_no` 取自 `Season N`，`series_key` 为去掉季后缀的规范化标题。
- 新增 `media_probe` 表缓存 ffprobe 元数据（宽高、时长、码率、视频/音频编码、容器、错误）；播放时按文件 mtime 懒探测并回写 `media_file.width/height`，详情页一次查询批量读取。
- 列表 `media_count` / `episode_count` 由每行两次查询改为整页一次 `group by item_id` 聚合；`episode_no>0` 直接判定集数。
- 空扫描保护：整库扫描发现 0 个含视频目录且库里仍有活跃条目时跳过 reconcile，记录 `lastScanErr`，避免挂载点为空时误删整库索引。
- 旧库启动时自动迁移并一次性回填派生字段（`catalog_derived_version=1`），无需全量重扫。
- 测试：`TestCatalogV2DerivedFieldsAndEmptyScanProtection` 覆盖派生字段、多季、探测缓存与空扫描保护；全量 `internal/server` 通过。

## Step 4 Emby 兼容层（2026-12-19）

- 新增 `internal/server/emby_compat.go`，对外提供 `/emby/*` 及根路径 `/System/*`、`/Users/*`、`/Items/*`、`/Videos/*`、`/Shows/*`、`/Sessions/*`；路径规范化支持 `/emby/emby/...`、双斜杠前缀。
- 认证复用 MMA 用户体系：`POST /Users/AuthenticateByName` 支持 JSON 与表单，校验 bcrypt，签发 `session_token(kind=emby)`，返回 `AccessToken/User/SessionInfo`；支持 `X-Emby-Token`、`X-MediaBrowser-Token`、`X-Emby-Api-Key`、`Authorization`/`X-Emby-Authorization` 的 `Token=`、`api_key` 查询参数；校验 `emby.access` 权限。
- 只读浏览：`System/Info/Public`、`System/Info`、`System/Ping`、`Users/Public`、`Users/{uid}`、`Users/{uid}/Views`、`Users/{uid}/Items`、`Items/{id}`、`Latest`、`Resume`、`FavoriteItems`、`Shows/{id}/Seasons`、`Shows/{id}/Episodes`、`Shows/NextUp`。
- 虚拟层级：`mv_<item public_id>` 电影、`se_<item public_id>` 季、`sr_<base64(lib\x00series_key)>` 剧集、`ep_<item public_id>_<media_file id>` 单集；多季按 `series_key` 聚合，季文件夹取父目录名作为剧名。
- 图片与播放：`Items/{id}/Images/{Primary|Backdrop}`；`Items/{id}/PlaybackInfo` 返回 `MediaSources`（DirectPlay/DirectStream=true、Transcoding=false）；`Videos/{id}/stream` 支持 Range，本地走 `handleLocalStream`、strm 走 `handleEmbyMedia` 代理；进度 `/Sessions/Playing*` 写入 `play_progress/play_history/media_user`。
- CORS：回显 Origin + credentials、允许私有网络预检；OPTIONS 返回 204。
- 测试：`TestEmbyCompatAuthBrowseAndPlay`、`TestEmbyCompatImageAndFormLogin` 覆盖登录、token 保护、Views/Items/Seasons/Episodes、图片、PlaybackInfo、Range 流与进度写入；全量 `internal/server` 通过。

## Step 5 Emby 客户端兼容补全（2026-12-19）

- 用户状态回写：新增 `POST/DELETE /emby/Users/{uid}/PlayedItems/{id}`、`POST/DELETE /emby/Users/{uid}/FavoriteItems/{id}`，复用 `catalogAction` 写 `media_user/item_user`，支持 `mv_` 与 `ep_` 虚拟 ID；越权库返回 403。
- 客户端能力/配置：`POST/GET /emby/Sessions/Capabilities*` 返回 204；`GET /emby/System/Configuration` 与 `/Public` 返回最小配置 JSON；`POST /emby/Items/{id}/Refresh` 返回 204。
- 保留已有 `Sessions/Playing*` 进度上报、`Users/{uid}/Items/Resume`、`FavoriteItems`、`Shows/NextUp` 占位。
- 测试：`TestEmbyCompatUserActionsAndCapabilities` 覆盖已看/未看、收藏/取消收藏、Capabilities、Refresh 与公开配置；全量 `internal/server` 通过。

## Step 6 多版本集合并与 NextUp（2026-12-19）

- 多版本集：同一 `series_key` 下不同文件夹（如 `Season 1 2016P` 与 `Season 1 2016P 高码率`）的同季同集合并为一个 Episode；`Id` 取首个版本，`MediaSourceCount` 为版本数。
- `PlaybackInfo` / `Items/{id}` / `Videos/{id}/stream` 支持 `MediaSourceId` 选择任意版本；进度上报按实际 `MediaSourceId` 写对应版本的 `play_progress`。
- 已看/未看、收藏/取消收藏对合并集的全部版本一起写入；`Series` 的 `ChildCount` 按季数、`RecursiveItemCount` 按唯一集数计算。
- `Shows/NextUp`：读取用户 `play_progress`，按最近播放剧集找到当前集，返回下一集（跳过已看），受库 ACL 限制。
- 测试：`TestEmbyCompatMultiVersionAndNextUp` 覆盖两版本合并、2 个 MediaSources、双版本已看回写、第二版本进度与 NextUp 到 E02；全量 `internal/server` 通过。

## Step 7 Emby 用户态回显与会话接口（2026-12-19）

- `Movie` 的 `UserData` 改为实时读 `item_user`/`play_progress`，返回 `Played`、`IsFavorite`、`PlaybackPositionTicks`；合并集 Episode 的 `UserData` 增加 `IsFavorite`（任一版本收藏即为 true）。
- `Users/{uid}/Items/Latest` 遇到剧集时用完整 `seriesRows` 生成 Series DTO，季数/集数不再只按单行计算。
- 新增会话接口：`GET /emby/Sessions` 返回 `[]`，`POST /emby/Sessions/Logout` 204，`POST/GET /emby/Sessions/Playing/Ping` 204。
- 新增别名：`GET /emby/Users/{uid}/Items/NextUp` → `NextUp`，`GET /emby/Users/{uid}/GroupingOptions` 返回 `[]`。
- 测试：`TestEmbyCompatMovieUserDataAndSessions` 覆盖电影收藏/已看回显、Sessions/Logout/Ping、Items/NextUp 与 GroupingOptions；全量 `internal/server` 通过。

## Step 8 Emby 客户端请求审计日志（2026-12-19）

- 新增 `emby_access.log`（数据目录下，0600），只记录 `/emby/*` 状态码 >= 400 的请求：时间、方法、路径（不含 query/token）、状态码、耗时、User-Agent。
- `handleEmbyCompat` 外层加状态记录器；`authMiddleware` 的 Emby 401/403 也会写入日志。
- 用途：真实客户端接入时直接看未知端点 404、鉴权失败 401、服务端 500，不记录播放流正常请求，避免刷屏。
- 测试：`TestEmbyCompatAccessLogRecordsErrors` 验证 404 与 401 均写入日志且包含 User-Agent；全量 `internal/server` 通过。

## Step 9 真实 Emby Web 客户端接入实测（2026-12-19）

- 客户端来源：`app.emby.media` 镜像到本地 `mirror/`，通过本地 HTTP 代理 `9444` 同时提供 `/web/*` 静态资源与 `/emby/*` API；`/web/serviceworker.js` 不返回，避免 Service Worker 缓存旧资源。
- 服务端兼容补全：路由大小写不敏感；`/web/index.html`、`/web/manifest.json`、`/web/strings/en-US.json` 可访问；版本号 `4.8.11.0`。
- 浏览链路：`embyUserDTO.Configuration` 补数组字段；`embyItemDetail` 支持 `lib_` 库根节点并按内容推断 `CollectionType`；`Series`/`Season` DTO 加 `IsFolder: true`。
- 图片：`GET /emby/.../images/...` 免 token（`embyItemsRoute` 图片分支、`embyImage` 去 auth、`rbac.go` 中间件旁路），列表海报正常显示。
- 播放链路：`embyUserDTO.Policy` 显式返回 `EnableMediaPlayback`/`EnableAudioPlayback`/`EnableVideoPlayback`；新增 `/emby/System/Endpoint` 返回 `IsLocal/IsInNetwork=true`；`PlaybackInfo` 去掉 `ErrorCode`（客户端把 `"NoError"` 当 truthy 拒绝）；`MediaSources` 用 `Protocol: "Http"`、`RequiredHttpHeaders: {}`，`Path` 指向 `/emby/Videos/{id}/stream?...`（Emby Web 对 Http 协议直接播放 `Path`）。
- 实测：Emby Web 登录后可见 6 个库与竖版海报，可进 Series → Season → Episode；对 H.264 1280x720 影片点击 Play，`<video>` 显示 1280x720、`readyState=4`、`currentTime` 持续前进，进度写入 `play_progress`。
- 限制：HEVC 4K 源在无 HEVC 解码器的 Chromium 中会 `MEDIA_ERR_DECODE`；当前 MVP 只做 DirectPlay，未实现转码/HLS。未知可选端点（`ThemeMedia`、`Intros`、`SpecialFeatures`、`Similar`、`DisplayPreferences/usersettings`）返回 404，不影响主流程。
- 测试：`TestEmbyCompat*` 全部通过；`go test -count=1 ./internal/server -run 'TestEmbyCompat'` ok。

## Step 10 HEVC/转码（2026-12-19）

- 设备画像：`PlaybackInfo` POST 解析客户端 `DeviceProfile.DirectPlayProfiles`，按 container/video codec/audio codec 判断能否 DirectPlay；`h265` 归一为 `hevc`，`.strm` 视为 `mp4` 容器；`DirectPlayProfiles` 为空时不限制。
- 转码路由：不能 DirectPlay 时返回 `SupportsTranscoding=true` 与 `TranscodingUrl=/Videos/{id}/transcode?MediaSourceId={fid}&api_key=...`（**相对路径，不能带 `/emby` 前缀**，`apiClient.getUrl` 会补 `/emby`）；`SupportsDirectPlay/SupportsDirectStream=false`，`TranscodingSubProtocol=http`、`TranscodingContainer=mp4`、`TranscodingMimeType=video/mp4`。
- 续播定位：Emby Web 把 `StartTimeTicks` 放在 `PlaybackInfo` 的 **query**（不是 body）；服务端同时兼容 body 的 `StartTimeTicks`/`StartPositionTicks` 与 query 的 `StartTimeTicks`/`StartPositionTicks`，并写入 `TranscodingUrl`；`/transcode` 将 ticks 换算为秒作为 ffmpeg `-ss` 输入定位。
- `.strm` 懒探测：`mediaProbeCached` 跳过 `.strm`，新增 `mediaProbeStrmCached` 解析 strm302 的真实 CDN 地址，用 ffprobe（带 `cdnUA`）探测并写入 `media_probe`；HEVC 4K 源据此正确判定不可 DirectPlay。
- 转码实现：`GET /emby/Videos/{id}/transcode` 调用 ffmpeg，参数 `-ss`（可选）`-user_agent cdnUA -reconnect 1 -reconnect_streamed 1 -reconnect_delay_max 2 -i INPUT -map 0:v:0 -map 0:a:0? -c:v libx264 -preset ultrafast -crf 26 -pix_fmt yuv420p -g 50 -vf scale='min(1920,iw)':-2 -c:a aac -b:a 128k -ar 48000 -ac 2 -movflags frag_keyframe+empty_moov+default_base_moof -f mp4 pipe:1`，64KB 分块 flush 输出 `video/mp4`；结束时 `Process.Kill()` 防止 ffmpeg 进程泄漏。
- 实测（Emby Web，`http://127.0.0.1:9444/web/`，国漫《一世独尊》HEVC 4K）：E01 点击 Resume，`<video>` src 带 `StartTimeTicks=1055670000`，`readyState=4`、`1920x1080`、`currentTime` 持续前进；播放后 `UserData.PlaybackPositionTicks` 由 `1055670000` 前进到 `1150210000`（续播偏移正确）。E02 点击 Play 同样转码播放成功（`1920x1080`、`readyState=4`）。此前 E02 卡在 `readyState=0` 是测试点击时页面尚未就绪，非服务端问题。
- 直连回归：H.264 1280x720 影片仍走 DirectPlay，不受转码改动影响。
- 测试：`TestEmbyCompatAuthBrowseAndPlay` 增加 HEVC profile 用例（断言 `SupportsDirectPlay=false`、`SupportsTranscoding=true`、`TranscodingUrl` 以 `/Videos/` 开头并含 `StartTimeTicks`）；`go test -count=1 ./internal/server` → `ok mma/internal/server 88.682s`。

## Step 11 HLS 分片（2026-12-19）

- 客户端适配：Emby Web 在 Chromium 走 hls.js（1.7.5，MSE）。`playbackmanager.js` 对 `TranscodingSubProtocol === "hls"` 设置 `playerStartPositionTicks = startPosition`，由客户端自己 seek，因此 `TranscodingUrl` 不再携带 `StartTimeTicks`。
- 服务端：`PlaybackInfo` 对不可 DirectPlay 的源返回 `TranscodingSubProtocol="hls"`、`TranscodingContainer="ts"`、`TranscodingMimeType="application/x-mpegURL"`、`TranscodingUrl=/Videos/{id}/master.m3u8?MediaSourceId={fid}&api_key=...`。
- 播放列表：`GET /emby/Videos/{id}/master.m3u8`（及 `main.m3u8`）按 `media_probe` 时长生成 VOD 播放列表，`#EXT-X-TARGETDURATION:4`，每 4 秒一段，`#EXTINF` 末段按剩余时长裁剪，URI 为相对路径 `seg_<i>.ts?MediaSourceId=...&api_key=...`，`Content-Type: application/vnd.apple.mpegurl`，`Cache-Control: no-store`。
- 分片：`GET /emby/Videos/{id}/seg_<i>.ts` 每次按需调用 ffmpeg：`-ss i*4 -t 4 -map 0:v:0 -map 0:a:0? -c:v libx264 -preset ultrafast -crf 26 -pix_fmt yuv420p -g 50 -vf scale='min(1920,iw)':-2 -c:a aac -b:a 128k -ar 48000 -ac 2 -output_ts_offset i*4 -muxdelay 0 -muxpreload 0 -f mpegts pipe:1`；`.strm` 输入加 `-user_agent cdnUA -reconnect 1 -reconnect_streamed 1 -reconnect_delay_max 2`。`-output_ts_offset` 放在输出端，配合 `-muxdelay 0 -muxpreload 0` 使分片 PTS 与时间线对齐（E02 `-ss 40 -t 2` 验证首包 PTS 40.000000）。
- 失败处理：先读 ffmpeg 第一块输出，若无任何数据则返回 `502 {"error":"segment transcode failed"}`，不再以空 200 让 hls.js 报 `Failed to find demuxer by probing fragment data`。
- 实测（Emby Web，E02 HEVC 4K）：hls.js 1.7.5 请求 `master.m3u8`（372 行 / 183 段）与 `seg_0.ts`、`seg_1.ts`，`<video>` 为 blob MSE，`readyState=4`、`1920x1080`、`currentTime` 从 3.9 推进到 7.95，无播放错误。将 E02 进度设为 40s 后点击 Resume，`currentTime` 定位到 40.00 并推进到 40.58，`readyState=4`、`1920x1080`，HLS 续播偏移正确。
- 已知限制：高频请求分片会触发 115 CDN `403 {"message":"115 pmt user 11-10"}`（冷却几分钟后恢复，期间分片返回 502）；E01/E02 在 104s 附近 `-ss ... -t 4` 出现 HEVC `Invalid NAL unit size` 解码错误并输出 0 字节，HLS 续播到该区间会失败；Step 10 的整段 fMP4 转码无 `-t` 时可跨过该区间。
- 测试：`TestEmbyCompatAuthBrowseAndPlay` 断言 HLS 字段（`TranscodingSubProtocol=="hls"`、`TranscodingUrl` 以 `/Videos/` 开头且含 `/master.m3u8` 与 `MediaSourceId=`）；`go test -count=1 ./internal/server -run 'TestEmbyCompat'` ok；`go build` 通过并部署 9216。

## Step 12 HLS 单会话分片（2026-12-19）

- 问题：Step 11 每个 4 秒分片都启动一次 ffmpeg 并重新请求 strm302/115 CDN，高频请求触发 115 `403 {"message":"115 pmt user 11-10"}`；E01 在 104s 附近 `-t 4` 分片输出 0 字节。
- 会话：`hlsGetSession` 以媒体 host_path 为键，为一次播放启动**单个** ffmpeg 进程，使用 `-f hls -hls_time 4 -hls_list_size 0 -hls_segment_filename <dir>/seg_%d.ts -start_number <idx> -hls_flags temp_file`，从请求的分片索引起始（`-ss idx*4`）连续生成后续分片；`index.m3u8` 出现对应 `seg_<i>.ts` 且文件非空后才返回该分片。
- 跳转：记录 `lastIdx`；当请求索引比 `lastIdx` 大 2 以上且目标分片尚未生成时（例如 hls.js 先探测 seg_0 再 seek 到 40s/105s），停止旧会话并从目标索引重启；向后跳转（`idx < startIdx`）同样重启。
- 时间戳：ffmpeg 参数加 `-vf setpts=PTS-STARTPTS,scale='min(1920,iw)':-2` 与 `-af asetpts=PTS-STARTPTS`，配合输出端 `-output_ts_offset start`、`-muxdelay 0 -muxpreload 0`，强制分片从 `start` 开始。修复 E01（HEVC 4K）在 104s 附近首帧 PTS 漂到 111.367 导致 hls.js 无法 append 的问题。
- 生命周期：空闲 2 分钟由 `hlsReap` 杀掉 ffmpeg 并删除临时目录；服务重启后旧临时目录不自动清理（演示环境可手动清 `/tmp/mma-hls-*`）。
- 实测：E02 Resume 40s，`currentTime` 40.00→40.20→42.21，`readyState=4`、`1920x1080`；E01 Resume 105.567s，`currentTime` 105.57→106.13→113.11，`buffered` 覆盖 `[104,116]`，`readyState=4`、`1920x1080`，跨过 104s 解码异常区间；E02 Play 0s 正常推进。服务端同时只有一个 ffmpeg 会话进程。
- 测试：`TestEmbyCompat` 通过；`go build` 通过并部署 9216。

## Step 13 续播预启动与 EXT-X-START（2026-12-19）

- 问题：Emby Web 的 hls.js 默认从 0 开始，先请求 `seg_0` 建立会话，再在首帧 timeupdate 后跳到 `playerStartPositionTicks`；服务端因此要在 `seg_0` 后重启会话到目标索引，续播等待约 14–20 秒。
- `PlaybackInfo` 生成的 `TranscodingUrl` 在 `StartTimeTicks > 0` 时附带 `&StartTimeTicks=<ticks>`；`embyHLSPlaylist` 读取该参数（也兼容 `StartPositionTicks`/`start` 秒），在媒体播放列表中输出 `#EXT-X-START:TIME-OFFSET=<秒>`，hls.js 在没有显式 `startPosition` 时据此直接定位到目标分片，不再请求 `seg_0`。
- 播放列表请求同时按 `startIdx = floor(秒/4)` 异步预启动 `hlsGetSession`；hls.js 随后请求 `seg_<startIdx>.ts` 时 ffmpeg 已在生成，进一步缩短首帧等待。播放列表本身仍覆盖完整时间线，客户端 seek 不受影响。
- 边界：`startSec >= duration` 时夹到 `duration-0.05`；`startIdx <= 0` 不预启动；`startSec` 为 0（从头播放）时不输出 `EXT-X-START`，行为与 Step 12 相同。
- 实测：E01 Resume 105.567s，点击 Resume 后约 9.35 秒出现 `currentTime=105.57`、`readyState=1`、`1920x1080`、`buffered [104,108]`；继续播放 `currentTime` 推进到 122.78、`buffered [104,124]`、`readyState=4`。服务端仅创建 `/tmp/mma-hls-*` 一个会话，`index.m3u8` 的 `#EXT-X-MEDIA-SEQUENCE:26`，ffmpeg 参数 `-ss 104.000 -start_number 26`，未出现 `seg_0` 会话。
- 测试：`TestEmbyCompat` 断言 `TranscodingUrl` 含 `StartTimeTicks=160750000` 且播放列表含 `#EXT-X-START:TIME-OFFSET=`，通过；`go build` 通过并部署 9216。

## Step 14 PlaybackInfo 阶段预启动（2026-12-19）

- 把 HLS 预启动从 `master.m3u8` 请求提前到 `PlaybackInfo`：`embyPlaybackInfo` 在构造完 MediaSources 后，若 `StartTimeTicks > 0` 且 `MediaSources[0].SupportsTranscoding == true`，用 `MediaSources[0].Id` 查 `media_file.host_path`，按 `RunTimeTicks` 夹取起始秒数后调用 `hlsPrestart(hp, idx)`。
- 抽出 `hlsPrestart(hp, idx)`：解析 `.strm` 目标、异步调用 `hlsGetSession`；播放列表 handler 复用同一函数，避免两处逻辑分叉。`idx <= 0` 或 `.strm` 为空时不启动。
- 实测：单独 POST `Items/<E01>/PlaybackInfo`（`StartTimeTicks=1055670000`，不可直放 DeviceProfile）后，未请求 `master.m3u8` 即出现 `/tmp/mma-hls-3599307507`，进程参数 `-ss 104.000 -start_number 26`；返回的 `TranscodingUrl` 为 `/Videos/ep_.../master.m3u8?MediaSourceId=1&StartTimeTicks=1055670000&api_key=...`。
- 浏览器 E01 Resume 105.567s：点击 Resume 到 `currentTime=105.57`、`readyState=1`、`1920x1080`、`buffered [104,108]` 约 8.51 秒（Step 13 为 9.35 秒）；续播正常推进。
- 测试：`TestEmbyCompat` 通过；`go build` 通过并部署 9216。

## Step 15 strm302 最终地址复用与审计（2026-12-19）

### 改动
- `hlsGetSession` 在 `input` 为 `/api/strm302/` 时先调用 `strm302LocationCached` 取最终 CDN Location（复用 probe/代理的 90s 缓存），直接把 CDN 地址交给 ffmpeg，不再让 ffmpeg 自己跟随 302。
- `hlsStopLocked` 不再立即删除旧会话目录：先 kill ffmpeg，目录延迟 30 秒清理，避免 seek 重启会话时另一个正在读已就绪分片的请求被 `RemoveAll` 打断。
- 实测：PlaybackInfo 预启动后 ffmpeg 输入为 `https://cdnfhnfile.115cdn.net/...?...&t=...` 而非 `192.168.1.2:8080/api/strm302/redirect`；E01 Resume 105.567s 首帧 8.68s（Step 14 为 8.51s，属测量噪声），`currentTime` 后续推进到 123.66s、`buffered [104,124]`、`readyState=4`。
- 结论：strm302 重定向实测 `time_redirect=0.00087s`、CDN TTFB `0.42s`，不是 8.5s 首帧的主要瓶颈；剩余耗时主要在 ffmpeg 4K HEVC seek/解码与首个 4 秒分片编码完成。

### 审计发现（2026-12-19）
1. **全量测试坑**：默认 `TMPDIR` 在 btrfs scratch 下，`TestPathMappingAndLibs` 会卡在 modernc sqlite fsync 导致全量超时；`TMPDIR=/tmp go test -count=1 ./internal/server` 全量通过（34.256s）。后续跑全量测试固定 `TMPDIR=/tmp`。
2. **未认证图片访问（已复现）**：`GET /emby/Items/<id>/Images/Primary` 无 token 返回 200（59KB）；`GET /emby/Videos/<id>/stream` 无 token 返回 401。原因：authMiddleware 对所有 GET `/images/` 放行，`itemAccessAllowed` 对 `u==nil` 返回 true。这是为了兼容 Emby Web `<img>` 不带 token 的必要妥协，但会暴露任意库的海报/背景（ACL 绕过）。后续如要收紧，需要给 Emby 图片加 cookie/签名 URL 或代理层注入 token。
3. **public 路径**：`/emby/System/Info` 无 token 返回 200；当前仅暴露版本/ServerId 等低敏信息，后续可评估是否收紧。
4. **HLS 会话并发**：已用延迟 30s 清理旧目录缓解 seek 重启时读旧分片的竞态；仍存在“重启会 kill 旧 ffmpeg，等待中的旧请求可能 502”的固有限制。
5. **预启动范围**：`PlaybackInfo` 只预启动 `MediaSources[0]`；多版本客户端选第二版本会浪费一次预启动；非播放类 PlaybackInfo 也可能触发预启动，依赖 2 分钟空闲回收。
6. **临时目录残留**：服务异常退出后 `/tmp/mma-hls-*` 不会自动清理；当前演示环境手动清理，后续可在启动时清理超过 1 小时的 `mma-hls-*`。
7. `go vet ./...` 无告警；`TestEmbyCompat` 通过。

## Step 16 Emby 图片鉴权与 Cookie（2026-12-19）

### 改动
- 移除 `authMiddleware` 对所有 GET `/images/` 的免鉴权放行；图片现在和流一样必须通过 Emby 鉴权与 `permEmbyAccess` 检查，并继续走 `itemAccessAllowed` 的库级 ACL。
- 新增 HttpOnly cookie `mma_emby_token`（`Path=/`、`SameSite=Lax`、30 天）：
  - `Users/AuthenticateByName` 成功后直接下发；
  - 任意已鉴权的 Emby 响应在 cookie 缺失或不一致时补发；
  - `embyTokenFromRequest` 增加 cookie 回退，因此 Emby Web 的 `<img>` 无需改前端即可继续加载海报。
- 图片请求支持三种凭据：`X-Emby-Token`/`Authorization` 头、`api_key` 查询参数、有效 `mma_emby_token` cookie。

### 验证
- 无 token `GET /emby/Items/<eid>/Images/Primary` → `401`；带 token → `200`（59250 字节），响应带 `Set-Cookie: mma_emby_token=...; Path=/; Max-Age=2592000; HttpOnly; SameSite=Lax`。
- 无 token `GET /emby/Videos/<eid>/stream` → `401`。
- Emby Web 清空 cookie 后用 localStorage token 打开 E01 详情页：cookie 被 `/emby/Users/...` 响应补发为 HttpOnly；页面 5 张图中 4 张完成、0 张 broken；点击 Play 从 0s 起播，`1920x1080`，`currentTime` 推进到 20.13s、`buffered [0.02,24.02]`、`readyState=4`。
- 新增 `TestEmbyImageRequiresAuthOrCookie`：登录 Set-Cookie、无 token 401、token 通过、cookie 通过。
- `CGO_ENABLED=0 go vet ./...` 通过；全量 `TMPDIR=/tmp go test -count=1 ./internal/server` 63.671s 通过。

### 备注
- 鉴权关闭时图片仍免鉴权（与全局关闭鉴权一致）。
- `/emby/System/Info` 仍是 public，仅暴露低敏信息。
- 依赖 cookie 的客户端首次请求图片前需要先有一次带 token 的 Emby API 响应（Emby Web 正常流程满足）；不支持 cookie 的客户端应在图片 URL 带 `api_key` 或使用 header。

## Step 17 System/Info 收紧（2026-12-19）

### 改动
- `embyPublicPath` 移除 `/system/info`，只保留 `/system/info/public`；`/emby/System/Info` 现在需要有效 Emby 凭据（token 或 `mma_emby_token` cookie）。
- 新增 `TestEmbySystemInfoRequiresAuth`：`/System/Info/Public` 无 token 200；`/System/Info` 无 token 401；登录后带 token 200。

### 验证
- `GET /emby/System/Info` 无 token → `401`；`GET /emby/System/Info/Public` 无 token → `200`；带 token `/System/Info` → `200`；`/emby/System/Ping` → `200`。
- Emby Web 清空 cookie 后用 localStorage token 启动：首页标题 `🐴 Emby`、库列表与 Continue Watching 正常渲染，`/emby/Users/...` 响应补发 HttpOnly `mma_emby_token`；E01 详情页 5 张图 4 张完成、0 broken，Resume 按钮出现。
- 目标测试 `TestEmbyCompat|TestEmbyImageRequiresAuthOrCookie|TestEmbySystemInfoRequiresAuth` 通过；`CGO_ENABLED=0 go vet ./...` 通过。

## Step 18 HLS 2 秒分片（2026-12-19）

### 改动
- `embyHLSSegmentSeconds` 从 4.0 改为 2.0；播放列表 `#EXT-X-TARGETDURATION` 按常量动态生成。
- ffmpeg 输出改为 `-hls_time 2`，并加 `-force_key_frames expr:gte(t,n_forced*2)` 保证每 2 秒一个关键帧/分片边界；`startIdx`、`-ss`、`-start_number`、`EXT-X-START` 自动按 2 秒计算。

### 验证
- 播放列表：`#EXT-X-TARGETDURATION:2`、`#EXTINF:2.000000`；会话目录 `/tmp/mma-hls-*` 生成 `seg_52.ts`、`seg_53.ts`…；ffmpeg 参数 `-ss 104.000 -start_number 52 -hls_time 2 -force_key_frames expr:gte(t,n_forced*2)`。
- E01 Resume 105.567s：首帧 **6.03s**（Step 15 为 8.68s、Step 14 为 8.51s），`currentTime=105.57`、`buffered [104,106]`、`readyState=1`；继续播放后 `ct=108.05`、`buffered [104,110]`、`readyState=4`，分片连续无断档。
- E02 Play 0s 回归：首帧 12.68s（冷启动/115 CDN 波动），`1920x1080`、`currentTime` 正常推进，未出现解码错误。
- `TestEmbyCompat` 通过。

## Step 19 0 秒起播预启动（2026-12-19）

### 改动
- `PlaybackInfo` 不再要求 `startTicks > 0`：只要 `MediaSources[0].SupportsTranscoding` 为 true，就按 `startSec / embyHLSSegmentSeconds` 计算 `idx`（下限 0）并调用 `hlsPrestart`。
- `hlsPrestart` 允许 `idx >= 0`；`embyHLSPlaylist` 的预启动条件改为 `startIdx >= 0`。
- 因此从 0 秒开始播放也会在 `PlaybackInfo`/播放列表阶段提前启动 `ffmpeg -ss 0.000`。

### 验证
- 直接 `POST /emby/Items/<E02>/PlaybackInfo`（无 `StartTimeTicks`，DeviceProfile 不能直放 HEVC）返回 `SupportsTranscoding=true`，随即出现 `/tmp/mma-hls-2456445975`，ffmpeg 参数 `-ss 0.000`。
- Emby Web 打开 E02 详情页时已触发预启动（详情页加载会调用 PlaybackInfo）；等待 5 秒后点击 Play：首帧 **2.71s**（Step 18 未预启动为 12.68s），`ct=0.12`、`buffered [0.02,2.02]`、`readyState=1`；继续播放 `ct=2.11`、`buffered [0.02,16.02]`、`readyState=4`。
- `TestEmbyCompat` 通过。

### 备注
- 由于 Emby Web 详情页加载即调用 PlaybackInfo，现在打开详情页就会预启动 0 秒会话，空闲 2 分钟后回收；后续如要避免仅浏览详情页浪费 CPU，可区分详情页预取与真实播放意图。

## Step 20 区分详情页预取与播放意图（2026-12-19）

### 改动
- `parseEmbyDeviceProfile` 增加解析 `IsPlayback`、`AutoOpenLiveStream`，返回第三个值 `playbackIntent`。
- `PlaybackInfo` 只有 `playbackIntent == true`（Emby Web 真正播放/续播时发送 `IsPlayback:true, AutoOpenLiveStream:true`）才调用 `hlsPrestart`；详情页预取（`IsPlayback:false`）不再启动 ffmpeg。

### 验证
- `POST /emby/Items/<E02>/PlaybackInfo` 带 `IsPlayback:false, AutoOpenLiveStream:false` → 200、`SupportsTranscoding=true`，1.5 秒后无 `/tmp/mma-hls-*`。
- 同一请求带 `IsPlayback:true, AutoOpenLiveStream:true` → 200，出现 `/tmp/mma-hls-52348901`，ffmpeg `-ss 0.000`。
- Emby Web 打开 E02 详情页等待 5 秒：无 `/tmp/mma-hls-*`、无 ffmpeg；点击 Play 后首帧 **5.98s**（Step 18 无预启动为 12.68s；Step 19 为 2.71s 是因为详情页提前 5 秒启动了 ffmpeg），`ct=0.12`、`buffered [0.02,2.02]`、`readyState=1`；继续播放 `ct=2.89`、`buffered [0.02,4.02]`、`readyState=4`。
- `TestEmbyCompat` 通过。

### 结论
- 仅浏览详情页不再浪费 ffmpeg；真实点击 Play/Resume 时仍通过 `PlaybackInfo` 预启动，首帧比完全无预启动快约 6.7 秒。

## Step 21 首段 1 秒、后续 2 秒分片（2026-12-19）

### 改动
- 新增 `hlsSegStart` / `hlsSegIndex` / `hlsSegCount` / `hlsSegDuration`：分片 0 覆盖 0–1s，之后每片 2s；`PlaybackInfo`、播放列表、`hlsGetSession` 的索引与 `-ss`/`-start_number` 全部改用这些函数。
- `idx == 0` 的 ffmpeg 会话使用 `-hls_time 1` + `-force_key_frames expr:gte(t,1+2*n_forced)`，产出 `seg_0.ts` 1s、`seg_1.ts` 之后 2s；`idx > 0` 的续播会话继续 `-hls_time 2` + `expr:gte(t,n_forced*2)`，与播放列表里 2s 分片对齐。

### 验证
- E02 播放列表：`#EXT-X-TARGETDURATION:2`、首段 `#EXTINF:1.000`（`seg_0.ts`），之后 `#EXTINF:2.000`；总 366 段（730s）。
- ffmpeg 会话目录 `/tmp/mma-hls-*`：`index.m3u8` 为 `#EXTINF:1.000000` 后接 `2.000000`；ffmpeg 参数含 `-force_key_frames expr:gte(t,1+2*n_forced) -hls_time 1 -start_number 0`。
- E02 Play 0s：首帧 **3.63s**（Step 20 为 5.98s），`ct=0.09`、`buffered [0.02,1.02]`、`readyState=4`；继续播放 `ct=3.43`、`buffered [0.02,5.02]`。
- E01 Resume 105.567s 回归：`hlsSegIndex` → 53、`hlsSegStart` → 105.000；首帧 7.45s（单会话），`ct=105.57`、`buffered [105,107]`；继续 `ct=108.88`、`buffered [105,109]`，时间线正确。
- `TestEmbyCompat` 通过。

## Step 22 修复搜索点播错资源与字幕显示（2026-12-19）

### 根因
- `catalogPlaylist` / `embyPlaylist` 只取同前缀条目前 300 条再找当前条目；JAV 库同一番号前缀常超过 300 条（如 ADN 790、NHDTB 1001），当前条目落在 300 名之后时 `pos=-1`，索引退回 0，播放器播到该前缀第 1 条（ADN-001），表现为“搜到了但点播放不是对应资源”。
- 前端 `openPlayer` 直接信任服务端返回的 `index`；索引漂移时也会播错。
- DPlayer 的 `loadedmetadata/canplay` 续播 seek 未做一次性保护，seek 后可能被再次拉回旧进度；DPlayer 字幕层可能被历史用户设置隐藏。原生 video 的 `<track>` 未显式设置 `mode=showing`。

### 改动
- `internal/server/catalog_media.go`：`catalogPlaylist` 改为 SQL 先算当前条目在整组同前缀条目中的位置，再按 `limit/offset` 取当前窗口；当前条目不在窗口或计数异常时只返回当前条目，绝不退回第 0 条。
- `internal/server/emby.go`：`embyPlaylist` 同样改为计数+窗口查询并校验 `items[idx]` 必须是当前条目。
- `web/viewer/src/player.ts`：`openPlayer` 强制校验/修正 `PL.idx` 指向请求 id；DPlayer 续播 seek 改为一次性；DPlayer 字幕初始化后调用 `subtitle.show()`；原生 video 字幕显式 `textTracks[0].mode="showing"`。
- 新增回归测试 `TestCatalogPlaylistBeyond300`（350 条同前缀条目，校验第 350 条播放列表索引指向自身）。

### 验证
- 修复前：`GET /api/emby/playlist?id=<ADN-500>` → `idx 0`，当前项为 ADN-001（错）。
- 修复后：ADN-500/501/502/503/504 全部 `idx 20` 且当前项 id 与请求一致；`GET /api/emby/play?id=<ADN-500>` 返回 ADN-500 与 1 条字幕。
- 浏览器：搜索 ADN-500 → 点卡片 → 播放，`#ptitle` 为 ADN-500、`video.currentSrc` 指向 ADN-500；跳到 1.5s，ArtPlayer `.art-subtitle` 显示「（和喝醉倒的人妻女主管）（在飯店瘋狂做愛到早上）」；切 DPlayer 后 `.dplayer-subtitle` 显示「（夏目彩春）」。
- `TestCatalogPlaylistBeyond300`、`TestEmbyListsAndHome`、`TestEmby*` 通过；`go vet ./...` 通过。

## Step 23 播放列表跨窗口续播（2026-12-19）

### 根因
- Step 22 把播放列表改成当前条目附近的 60 条窗口后，`playNext` 只检查窗口内 `PL.idx + 1`；当前条目在窗口末条（如 ADN-624）时直接提示“已是最后一个”，但同前缀后面还有条目（ADN-625…），自动下一页会停住。
- 窗口位置没有暴露 `total/pos/start`，前端无法知道窗口外是否还有下一集，也无法请求下一窗口。

### 改动
- `internal/server/catalog_media.go`：新增 `catalogPlaylistWindow(pub, limit, offset)`；`offset < 0` 时保持围绕当前条目的居中窗口，`offset >= 0` 时从绝对位置取窗口且不因末尾不足 `limit` 而回退；返回 `total/pos/start`。`catalogPlaylist` 保留原签名并调用新函数。
- `internal/server/routes.go`：`/api/emby/playlist` 支持 `offset` 查询参数。
- `web/viewer/src/player.ts`：`PL` 记录 `total/pos/start`；`playNext` 到窗口末条且 `pos+1 < total` 时，以 `offset = start + items.length` 请求下一窗口并打开其第一条；窗口内仍按原逻辑切下一条。
- `internal/server/emby_compat_test.go`：`TestCatalogPlaylistBeyond300` 增加 `total/pos/start` 断言与下一窗口断言（TST-300 窗口末条 TST-339 → offset 下一窗口首条 TST-340）。

### 验证
- API：ADN-500 `pos=498 start=478 index=20 total=790`，`offset=538` 返回下一窗口首条 ADN-541；ADN-539/540 索引仍指向自身。
- 浏览器：搜索 ADN-583 → 播放 → 播放列表选窗口末条 ADN-624（idx 59）→ 触发 `ended` → 自动切到 ADN-625，新窗口 60 条、首条 ADN-603、idx 20；再次 `ended` 窗口内正常切到 ADN-626（idx 21）。
- `TestCatalogPlaylistBeyond300`、`TestEmbyCompat` 通过；全量 `go test ./internal/server` 通过（43.234s）；`CGO_ENABLED=0 go vet ./...` 通过。

## Step 25 前台模块化：拆出 library.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/library.ts`：从 `series.ts` 抽出媒体库列表相关逻辑（`LIBSTATE`/`LIBCACHE`/`LIBCARD_STYLE`、卡片渲染 `libCard*`、滚动加载 `libLoadNext`/`libScroll`、媒体库页 `renderLib`），通过 `initLibrary({ getCap, currentPage, currentLib, ensureLibs, openFolderDetail })` 注入依赖。
- `web/viewer/src/series.ts` 只保留搜索与影片/剧集详情，删除媒体库代码并收窄 `SeriesDeps`（不再依赖 `getCap/currentLib/ensureLibs/openFolderDetail`）；`renderSearch` 从 `./library` 导入 `libCard`。
- `web/viewer/src/shell.ts` 的 `renderLib` 改为从 `./library` 导入；`overview.ts` 的 `libCard` 也改从 `./library` 导入；`main.ts` 增加 `initLibrary` 装配。
- 无后端行为变更。

### 验证
- `npm run build -w viewer` 通过（`index-B7LA7jAl.js` 71.29 kB），`tsc --noEmit -p viewer/tsconfig.json` 无报错。
- 9216 部署后浏览器回归：首页正常（32 个链接、Hero/继续播放/rail 渲染）、媒体库 A 页 `20,269 部 · 已加载 60 部` 且 `#libGrid .lcard` 60 张、搜索 ADN-500 1 张卡片并点击进入详情正常；页面无 JS 报错。

## Step 26 播放器稳定性与交互修正（2026-12-19）

### 问题
- 播放中途偶发回到开头，进度条停在旧位置，最大化/缩小和返回按钮无响应，只能刷新。
- 非全屏时点击播放器外的背景区域会立即关闭播放器。

### 原因与修复
- **中途错误恢复从 0 重开**：原 `error` 处理直接取 `CUR.time()`，媒体错误时浏览器可能已把 `currentTime` 重置为 0，导致从 0 转码重开。现在用 `LAST_POS` 记录最近有效绝对播放位置（含转码偏移），错误时从该位置续播；先重试原直链一次，再失败才回退 ffmpeg 转码。
- **全屏状态残留**：切换/恢复播放器前先退出全屏并移除 `landscape-fs`，避免旧播放器被销毁后浏览器/弹层卡在全屏；`fullscreenchange` 只在移动端加 `landscape-fs`，桌面端不再把弹层改成固定全屏布局；补 `#pvideo:fullscreen` 尺寸规则。Esc 在全屏时只退出全屏，不再同时关闭播放器。
- **进度条/续播位置错乱**：媒体元数据多次触发时只恢复一次，避免 `loadedmetadata`/`ready` 把进度反复拉回初始位置；`sendProgress` 统一用绝对时间，并优先使用 `PLAYER.duration_ticks`（catalog 播放响应补上 `duration_ms*10000`），避免转码流用剩余时长误判“已播完”而清掉进度。
- **自动下一集继承旧时间**：`switchVersion` 在剧集模式下不再把上一集播放位置带到下一集；只有切换同一作品的不同版本才保留当前时间。
- **点击背景误关闭**：移除 `#pmodal` 背景点击关闭监听，播放器只能通过返回按钮或 Esc 关闭。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json` 通过，`npm run build -w viewer` 通过（`index-Jc79zOcT.js` 72.12 kB）。
- `go vet ./...` 通过，`go test ./internal/server` 通过（37.223s）。
- 9216 实测：点击播放器外背景区域后 `#pmodal` 保持 `pmodal show`；在 01:01:00 派发 `error` 后自动从 3663s 续播并提示“播放中断，已从 01:01:00 继续”；关闭再打开续播到 3672s；页面无 JS 报错。

## Step 27 网页全屏/ESC 卡死与黑屏修正（2026-12-19）

### 问题
- 播放器进入网页全屏后按 ESC 不返回小窗口；再点全屏/缩小图标无反应，画面黑屏，只能刷新。
- 根因：ArtPlayer `fullscreenWeb` 默认把 `.art-video-player` 节点移动到 `document.body`。在网页全屏状态下按 ESC 时，旧版全局 Esc 监听先关闭播放器并销毁容器内播放器，移到 body 的全屏节点没有被清理，留下一个全屏孤儿节点盖住整个页面；同时移动 `<video>` 节点本身也容易造成黑屏。

### 修复
- `Artplayer.FULLSCREEN_WEB_IN_BODY = false`：网页全屏改为留在 `#pvideo` 容器内、用 fixed 定位铺满，不再移动 `<video>`，避免黑屏和孤儿节点。
- `destroyPlayer` 销毁前先把 `art.fullscreenWeb` 置回 false，并清理 `body > .art-video-player` 残留节点。
- Esc 监听改为捕获阶段：原生全屏时调用 `exitFullscreen()` 只退出全屏；ArtPlayer 网页全屏时置 `fullscreenWeb=false` 只退回小窗口；只有既非原生全屏也非网页全屏时才关闭播放器。
- 网页全屏下点返回关闭播放器，同样先退出网页全屏再销毁。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json`、`npm run build -w viewer` 通过。
- 9216 实测：网页全屏时 `.art-video-player` 仍挂在 `#pvideo` 下（`body > .art-video-player` 为 0），按 Esc 后 `art-fullscreen-web` 消失、`#pmodal` 仍为 `pmodal show`、播放器数量 1；再次点击网页全屏可正常进入；原生全屏按 Esc 回到小窗口后可再次进入；网页全屏下点返回关闭后播放器节点为 0。

## Step 28 前台模块化：拆出 detail.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/detail.ts`：把详情弹窗（`DETAIL`、`closeDetail`、`playDetailVersion`、`openDetail`、`fillDetailCommon`、`openFolderDetail`）从 `player.ts` 抽出。
- `detail.ts` 通过 `initDetail({ openPlayer, openFolderPlayer, getSid })` 注入播放器与播放列表依赖，不反向导入 `player.ts`，避免循环依赖。
- `player.ts` 删除详情弹窗代码，只保留播放器引擎、播放列表、版本/字幕切换、文件夹播放与全屏；在模块装配时初始化 detail 并继续导出 `openDetail/openFolderDetail/closeDetail` 保持现有调用方不变。
- `web/viewer/src/player.ts` 从 657 行降到约 550 行；`detail.ts` 约 118 行。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json` 通过，`npm run build -w viewer` 通过（`index-e9Zy6DtM.js` 72.88 kB）。
- 9216 部署后浏览器回归：影片详情页点播放 → 播放器内点“ⓘ 详情” → `#dmodal` 打开，标题 `ADN-500 与醉酒的人妻女上司在宾馆疯狂做爱到早上。`，版本数 1，页面无 JS 报错；点 `#dclose` 关闭后 `#dmodal` 变回 `pmodal`。

## Step 29 前台模块化：拆出 folder.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/folder.ts`：把文件夹库播放逻辑 `startFolderItem`、`openFolderPlayer` 从 `player.ts` 抽出，通过 `initFolder({ setPlayer, setPL, setSubIdx, renderEngines, playItem, renderVersions, renderSubs, mount, destroy })` 注入播放器状态与渲染函数，不反向导入 `player.ts`。
- `player.ts` 的 `playItem` 改为调用 `folder.ts` 的 `startFolderItem`；`openFolderPlayer` 继续从 `player.ts` 导出，保持 `main.ts`/`overview.ts` 调用不变。
- `player.ts` 从约 550 行降到 509 行；`folder.ts` 55 行。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json` 通过，`npm run build -w viewer` 通过（`index-CqMWdCjY.js` 73.23 kB）。
- 9216 部署后浏览器回归：影片详情页点播放，`#pmodal` 打开、ArtPlayer 1 个；播放器内点“ⓘ 详情”正常打开 `#dmodal`，标题 `ADN-500 与醉酒的人妻女上司在宾馆疯狂做爱到早上。`，页面无 JS 报错。
- 9216 当前媒体库均为 `local` 类型，没有 `folder` 类型库；文件夹播放路径本次完成构建与接口/模块装配检查，未在浏览器点击实测。

## Step 30 前台模块化：拆出 ext.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/ext.ts`：把外部播放器弹窗 `extScheme`、`closeExt`、`openExt` 以及弹窗事件绑定 `bindExt` 从 `player.ts` 抽出。
- 通过 `initExt({ getURL })` 注入当前播放链接获取函数（`player.ts` 的 `playerStreamURL`），`ext.ts` 不依赖播放器内部状态。
- `player.ts` 删除外部播放器绑定代码，`bindPlayer` 里调用 `bindExt()`；Esc 关闭弹窗继续使用 `ext.ts` 的 `closeExt`。
- `player.ts` 从 509 行降到约 482 行；`ext.ts` 41 行。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json` 通过，`npm run build -w viewer` 通过（`index-Dv_uxMMN.js` 73.35 kB）。
- 9216 部署后浏览器回归：ADN-500 播放器打开后点“外部播放”，`#extModal` 显示 `extmodal show`，`#extUrl` 为 `http://127.0.0.1:9216/api/stream?id=f20b7c26b2e61d056e0a488b3a676680b19f9a87`；点 `#extClose` 后关闭；页面无 JS 报错。

## Step 31 前台模块化：拆出 fullscreen.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/fullscreen.ts`：把全屏/移动端横屏控制 `isMobileUI`、`lockPlayerLandscape`、`enterPlayerFullscreen`、`exitPlayerLandscape` 与 `fullscreenchange` 监听从 `player.ts` 抽出。
- 新增 `initFullscreen()` 负责注册 `fullscreenchange`；`player.ts` 在模块加载时调用一次，并继续调用 `enterPlayerFullscreen()` / `exitPlayerLandscape()`。
- `player.ts` 从约 482 行降到 439 行；`fullscreen.ts` 49 行。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json` 通过，`npm run build -w viewer` 通过（`index-CBQJ4WRa.js` 73.37 kB）。
- 9216 部署后浏览器回归：ADN-500 播放器打开后真实点击底部“全屏”按钮，`document.fullscreenElement` 为 `#pvideo`；按 Esc 退出全屏，`document.fullscreenElement` 为空，`#pmodal` 仍为 `pmodal show`；页面无 JS 报错。

## Step 32 前台模块化：拆出 engine.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/engine.ts`：把播放器引擎层 `destroyPlayer`、`curVideo`、`absTime`、`fmtClock`、`sendProgress`、`transcodeURL`、`mountEngine`、`renderEngines` 从 `player.ts` 抽出。
- 通过 `initEngine({ getCUR/setCUR, getPLAYER, getRATE, getSUB_IDX, getLAST_POS/setLAST_POS, getPROG_T/setPROG_T, getENG/setENG, playNext })` 注入播放器状态与回调，`engine.ts` 不反向导入 `player.ts`。
- `player.ts` 从 439 行降到 287 行；`engine.ts` 约 180 行。

### 验证
- `tsc --noEmit -p viewer/tsconfig.json` 通过，`npm run build -w viewer` 通过（`index-CQcLNA2i.js` 74.11 kB）。
- 9216 部署后浏览器回归：ADN-500 播放器打开正常，ArtPlayer 1 个；切换到“原生 video”后 `#pnative` 出现、ArtPlayer 节点为 0；切回 ArtPlayer 后播放器恢复 1 个；页面无 JS 报错。

## Step 32 后全项目漏洞与 BUG 筛查修复（2026-12-19）

### 发现与修复
1. **本地文件读取根目录越界（高危）** — `internal/server/folder.go` 的 `allowedMediaFile` 把空的 `EmbyMediaHost` 解析为进程工作目录，且空根目录会被回退成 `/`，可能导致 `/api/local/stream` 读取任意本地文件。改为只信任非空配置根目录，空根直接跳过；新增 `internal/server/security_test.go` 覆盖空配置拒绝与配置根目录边界。
2. **路径映射空 Host（中危）** — `internal/server/features.go` 的 `hostPathRoot` 跳过 `Host` 或 `Container` 为空的映射，避免空根目录再次落到当前工作目录。
3. **登录暴力破解（中危）** — 新增 `internal/server/loginlimit.go`，网页 `/api/login` 与 Emby `/emby/Users/AuthenticateByName` 共用按「客户端 IP + 用户名」的内存限速：5 分钟内失败 8 次锁定 5 分钟，返回 `429` 与 `Retry-After`，成功登录后清零；不依赖外部存储。
4. **登出审计丢失（BUG）** — `handleLogout` 先撤销会话再查当前用户，导致 `logout` 审计永远记录不到用户；改为先取用户再撤销会话。
5. **会话 last_seen 写放大（性能）** — `sessionUser` / `embyUserByToken` 原来每个请求都写一次 SQLite；改为 `touchSession` 按 token 最多每 60 秒写一次，降低读写锁竞争。
6. **重启后首个播放列表请求卡顿（性能）** — `bootstrap` 完成后立即跑 `maintenance`（cleanup + FTS 全量 count）与首个请求争抢冷 IO；改为 ready 后延迟 3 秒再跑。实测重启后首个 `/api/emby/playlist` 由约 7.8s 降到 0.30s。
7. **后台存储型 XSS 风险（中危）** — `web/admin/src/logs.ts` 的 `stage`、`task_id` 未转义/未编码就拼进 `innerHTML`；改为 `esc` + `encodeURIComponent`。`web/admin/src/actresses.ts` 的 `avatar` 未转义且 `onerror` 内联拼接演员名；改为 `esc` 与固定安全回退。`web/viewer/src/detail.ts` 的版本宽高改为 `esc` 后输出。

### 验证
- `CGO_ENABLED=0 GOFLAGS=-mod=mod go vet ./...` 通过；`go test -count=1 ./...` 通过（含新增安全测试）。
- `npm run build -w viewer` 与 `npm run build -w admin` 通过，产物 `index-Dpabn7H_.js`、`index-DJHb5rkw.js`。
- 9216 部署后实测：连续 9 次错误登录返回 `401×8 + 429`，正确账号仍可 `200` 登录；重启后首个 `/api/emby/playlist` 返回 `200` 耗时 `0.298s`；浏览器打开 ADN-500 播放器正常（1 个 ArtPlayer，标题正常，`__errs []`）。

## Step 33 前台模块化：拆出 versions.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/versions.ts`（138 行）：从 `player.ts` 抽出 `renderSubs`、`playerVersionInfo`、`playerEpisodeInfo`、`renderEpisodeBadge`、`updatePlayerTitle`、`renderVersions`、`switchVersion`。
- 通过 `initVersions({ getPLAYER/setPLAYER, getSUB_IDX/setSUB_IDX, mountEngine })` 注入播放器状态与引擎挂载，`versions.ts` 只依赖 `engine.ts` 的 `absTime`，不反向导入 `player.ts`。
- `player.ts` 从 287 行降到 196 行，只保留播放列表/打开关闭/事件绑定与模块初始化。

### 验证
- `npm run build -w viewer` 通过（`index-BllLFQWX.js` 74.52 kB）。
- 9216 部署后浏览器回归：ADN-500 播放器正常，标题正确；版本下拉隐藏、字幕下拉 2 项、徽标显示「版本 · 默认 · 共 1 个版本」；切换字幕到「简体中文」后播放器仍为 1 个、无 JS 报错；详情弹窗打开/关闭正常，`__errs []`。

## Step 34 前台模块化：拆出 playlist.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/playlist.ts`（145 行）：从 `player.ts` 抽出 `playNext`、`playItem`、`startItem`、`openPlayer`、`closePlayer` 与 `PENDING` 状态。
- 通过 `initPlaylist` 注入 `PLAYER/CUR/PL/SUB_IDX/LAST_POS/ENG` 读写器；`playlist.ts` 直接调用 `engine.ts`、`versions.ts`、`folder.ts`、`fullscreen.ts`，不反向导入 `player.ts`。
- `player.ts` 从 196 行降到 **107 行**，只保留状态声明、模块初始化、`bindPlayer` 与对外 re-export。

### 验证
- `npm run build -w viewer` 通过（`index-B5v_qmuq.js` 74.91 kB）。
- 9216 浏览器回归：ADN-500 打开播放器正常，播放列表 60 项；切换列表到第 2 项后标题变为 `ADN-481 …`、播放器仍 1 个；点击关闭后 `pmodal` 移除 `show`、ArtPlayer 0 个；`__errs []`。

## Step 35 前台模块化：拆出 controls.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/controls.ts`（68 行）：从 `player.ts` 抽出 `bindPlayer` 的全部 DOM 事件绑定（关闭、详情、Esc、自动下一集、复制/新窗口打开、全屏、倍速、Emby 跳转）。
- 通过 `initControls` 注入 `PLAYER/CUR/RATE` 访问器，`controls.ts` 直接依赖 `detail/ext/fullscreen/playlist`，不反向导入 `player.ts`。
- `player.ts` 从 107 行降到 **79 行**，只保留状态声明、模块初始化与对外导出。

### 验证
- `npm run build -w viewer` 通过（`index-CcXAar4y.js` 75.15 kB）。
- 9216 浏览器回归：登录后打开 ADN-500 播放器正常；倍速按钮 `1× → 1.5×`；详情按钮打开弹窗且标题正确；关闭详情后按 Esc 关闭播放器，`pmodal` 移除 `show`、ArtPlayer 0 个；`__errs []`。

## Step 36 前台模块化：拆出 seriesdetail.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/seriesdetail.ts`（474 行）：承接影片详情/剧集三层渲染、版本与演员展示、播放按钮、收藏/已看操作、文件级操作、返回键逐层导航。
- `series.ts` 从 500 行降到 **44 行**，只保留 `renderSearch`、`SeriesDeps` 与初始化；`initSeries` 同时调用 `initSeriesDetail(d)`，并 re-export `renderMovie` 保持 `shell.ts` 调用不变。
- 详情模块使用独立 `SeriesDetailDeps`（`currentPage/currentMovieId/currentMovieRoute/openPlayer`），不依赖搜索字段。

### 验证
- `npm run build -w viewer` 通过（`index-D71IyRA0.js` 75.18 kB）。
- 9216 浏览器回归：ADN-500 详情页渲染正常（标题、版本 1 个、演员 1 个）；点击播放打开播放器且标题正确；关闭后 `pmodal` 移除 `show`；搜索 `ADN-500` 返回 1 条结果；`__errs []`。

## Step 37 前台模块化：拆出 moviedetail.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/moviedetail.ts`（146 行）：承接 `renderMovie` 的影片详情渲染（版本选择、演员/剧照、收藏/已看、播放、海报/剧照灯箱）。
- `seriesdetail.ts` 缩到 347 行，只保留剧集三层渲染（剧集/季/单集）、文件级操作、返回键逐层导航；导出 `renderSeriesRoute` 与 `clearSeriesState`。
- `series.ts` 的 `initSeries` 同时初始化 `initSeriesDetail` 与 `initMovieDetail`，`renderMovie` 改为从 `moviedetail.ts` 重新导出。
- 两个详情模块使用各自的依赖接口（`MovieDetailDeps` / `SeriesDetailDeps`），不互相反向依赖。

### 验证
- `npm run build -w viewer` 通过（`index-CJ9Sd7Eu.js` 75.24 kB）。
- 9216 浏览器回归：ADN-500 影片详情正常（标题、版本 1 个）；《一世独尊》剧集详情正常（标题、12 张卡片）；点单集卡片进入 `#/movie/.../episode/1/1` 且显示媒体源信息；回到 ADN-500 点击播放，播放器打开且标题正确；关闭后 `pmodal` 移除 `show`；`__errs []`。

## Step 38 前台模块化：拆出 episodedetail.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/episodedetail.ts`（174 行）：承接 `renderSeriesRoute` 与剧集首页/季页/单集页渲染。
- `seriesdetail.ts` 缩到 185 行，保留剧集公共辅助、导航与操作绑定（`seriesBindNav` 改为接收 rerender 回调，不再直接依赖路由渲染）。
- `moviedetail.ts` 改为从 `episodedetail.ts` 导入 `renderSeriesRoute`；`seriesdetail.ts` 导出 `setSeriesState` 供渲染入口写入当前剧集状态。
- 依赖方向单向：`episodedetail` → `seriesdetail`，`moviedetail` → `episodedetail` + `seriesdetail`。

### 验证
- `npm run build -w viewer` 通过（`index-BklQjDtD.js` 75.26 kB）。
- 9216 浏览器回归：《一世独尊》剧集首页正常（标题、12 张卡片）；单集页显示媒体源信息；季页显示 165 行剧集；点击单集收藏后仍在原路由且页面正常；切回 ADN-500 影片详情 `#kbPlay` 正常；`__errs []`。

## Step 39 前台模块化：拆分 overview.ts（2026-12-19）

### 改动
- 新增 `home.ts`（239 行）：承接 `renderOverview` 与 `renderKkbHero`，依赖 `HomeDeps`，并导入 `continue.ts` 的 `updateContinueMore`。
- 新增 `favorites.ts`（83 行）：承接收藏页 `renderFavorites`、分页加载与取消收藏逻辑。
- 新增 `continue.ts`（62 行）：承接继续播放完整列表 `renderContinue` 与 `updateContinueMore`。
- `overview.ts` 缩到 19 行，作为门面：保留 `OverviewDeps`、`initOverview`，并 re-export `renderOverview/renderFavorites/renderContinue/renderKkbHero`，`shell.ts` 与 `main.ts` 调用不变。

### 验证
- `npm run build -w viewer` 通过（`index-BQFrKym3.js` 75.28 kB）。
- 9216 浏览器回归：首页 8 条轮播、Hero 标题「大山雀副菌」、最新入库 20 张卡片；收藏 ADN-500 后收藏页显示 1 部/1 张卡片；继续播放页空状态正常；`__errs []`。

## Step 40 前台模块化：拆出 hero.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/hero.ts`（88 行）：承接 `renderKkbHero` 与独立 `HeroDeps`（`currentPage/openFolderDetail/openFolderPlayer/openPlayer`）。
- `home.ts` 从 239 行降到 **167 行**，`initHome` 同时调用 `initHero(d)`；`renderOverview` 改为导入 `hero.ts` 的 `renderKkbHero`。
- `overview.ts` 门面改为从 `hero.ts` 导入并 re-export `renderKkbHero`，对外 API 不变。

### 验证
- `npm run build -w viewer` 通过（`index-DBo8Mp8q.js` 75.31 kB）。
- 9216 浏览器回归：首页 Hero 显示「大山雀副菌」、8 个圆点；点击第 2 个圆点标题切为「严重的奥尔加成瘾4」；点击详情跳转到对应 `#/movie/3de33b2b43fe1962d752456b968f59960127478a`；首页 8 条轮播；`__errs []`。

## Step 41 前台模块化：拆出 homerail.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/homerail.ts`（133 行）：承接首页卡片渲染、已看操作、`loadRail` 加载/重试、继续播放刷新、最新入库标签、IntersectionObserver 懒加载与空库提示。
- `home.ts` 从 167 行降到 **54 行**，只保留首页骨架、`HomeDeps` 初始化与 `renderOverview` 入口。
- `initHome` 同时初始化 `initHero` 与 `initHomeRails`；`renderOverview` 构建 DOM 后调用 `startHomeRails(c, hr)`。
- `homerail.ts` 使用独立 `HomeRailDeps`（`currentPage/openFolderDetail/startRail`）。

### 验证
- `npm run build -w viewer` 通过（`index-C4p4jKfb.js` 75.36 kB）。
- 9216 浏览器回归：首页 8 条轮播；最新入库 20 张卡片、标签「近一周新入库 11,076 部」；Hero 标题「大山雀副菌」；点击最新入库首张卡片跳到 `#/movie/263d0605547c9abaab23f6bf3fa59766d92199f5`，详情页 `#kbPlay` 正常、标题「大山雀副菌」；`__errs []`。

## Step 42 前台模块化：拆出 router.ts 与 realtime.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/router.ts`（58 行）：`PAGES` 路由表、`currentPage/currentMovieRoute/currentMovieId/currentLib/currentSearchTerm`、`route`、后台路径重定向、导航点击与 `hashchange` 绑定、能力版本 `CAP`。
- 新增 `web/viewer/src/realtime.ts`（29 行）：`initRealtime` SSE 订阅与 700ms 防抖刷新逻辑。
- `shell.ts` 从 248 行降到 **169 行**，保留登录、主题、搜索弹层、自定义滚动条、顶栏磁盘、`ensureLibs`、`startRail`；通过 re-export 保持对 `main.ts` 的对外 API 不变。

### 验证
- `npm run build -w viewer` 通过（`index-DeEXhPYy.js` 75.36 kB）。
- 9216 浏览器回归：登录后首页最新入库 20 张卡片、面包屑「首页」；点导航「收藏」→ `#/favorites`、面包屑「收藏」、`#favSub`「1 部收藏」；点搜索按钮弹层打开，回车搜索 `ADN-500` → `#/search/ADN-500`、面包屑「搜索」；`__errs []`。

## Step 43 前台模块化：拆出 libcard.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/libcard.ts`（98 行）：媒体库卡片渲染（`libCardTitle/libCardAttrs/libCardFields/libCardDate/libCardHome/libCardEmby/libCardForLib`）、通用 `libCard`、卡片样式切换（`libStyleSync/libStyleSet`）。
- `library.ts` 从 192 行降到 **112 行**，保留媒体库页骨架、`LIBSTATE/LIBCACHE`、分页加载、滚动加载、文件夹/详情点击与缓存恢复。
- `libcard.ts` 通过 `initLibCard({getCap,getState})` 注入依赖，不反向导入 `library.ts`；`library.ts` 重新导出 `libCard` 供 `favorites/continue/series` 使用。

### 验证
- `npm run build -w viewer` 通过（`index-DM_cNCKx.js` 75.43 kB）。
- 9216 浏览器回归：`#/lib/国漫` 加载 60 张卡片，`#libSub`「81 部 · 已加载 60 部 · Emby 库」，面包屑「首页 / 国漫」；点首张《一世独尊》→ `#/movie/65c5e0fb2b15e2347fa8a6b2d5c0bb645697ba8d`，剧集页 `.se-wrap` 与标题正常；返回后点「加载更多」→ 81 张、`#libSub`「81 部 · 已加载 81 部 · Emby 库」；`__errs []`。

## Step 44 前台模块化：拆出 enginecore.ts 与 enginemount.ts（2026-12-19）

### 改动
- 新增 `web/viewer/src/enginecore.ts`（59 行）：引擎依赖注入（`initEngine/getDeps`）、`destroyPlayer/curVideo/absTime/fmtClock/sendProgress/transcodeURL`。
- 新增 `web/viewer/src/enginemount.ts`（119 行）：`mountEngine`、ArtPlayer/DPlayer/原生 video 初始化、字幕、进度恢复、`timeupdate/ended/error` 事件与转码回退。
- `engine.ts` 从 187 行降到 **23 行**，只保留播放器切换 `renderEngines` 与对外 re-export，API 不变。
- 修复拆分中 `renderEngines` 漏引入 `absTime` 导致的 `ReferenceError`。

### 验证
- `npm run build -w viewer` 通过（`index-Da3LSCho.js` 75.47 kB）。
- 9216 浏览器回归：ADN-500 播放器正常；播放器按钮 `ArtPlayer,DPlayer,原生 video`；切「原生 video」→ `#pnative` 存在、1 个 video；切回 ArtPlayer → `.art-video-player` 存在、1 个 video；`window.__errs []`。

## Step 45 前台模块化：拆分 seriesdetail（2026-12-19）

### 改动
- 新增 `web/viewer/src/serieshelpers.ts`（53 行）：季/集标签、分组、缩略图、文件元信息、路由生成、进度百分比、单集操作按钮与单集卡片渲染。
- 新增 `web/viewer/src/seriesactions.ts`（56 行）：剧集收藏/已看切换与单集文件级操作。
- 新增 `web/viewer/src/seriesnav.ts`（74 行）：播放版本、逐层返回、剧集卡片/播放/返回按钮绑定、Backspace 逐层返回监听。
- `seriesdetail.ts` 从 185 行降到 **34 行**，保留 `SERIES_STATE` 存取、`initSeriesDetail` 与对外 re-export。

### 验证
- `npm run build -w viewer` 通过（`index-BA0zc1TP.js` 75.61 kB）。
- 9216 浏览器回归：《一世独尊》`#/movie/65c5...` `.se-wrap` 正常、标题「一世独尊」、12 张 `.se-card`；单集路由 `#/movie/.../episode/1/1` 媒体源信息正常；Backspace 逐层返回 episode → season → 剧集首页；收藏按钮切换 `＋ 收藏` → `✓ 已收藏` 再恢复；`window.__errs []`。

## Step 46 前台模块化：拆分 episodedetail（2026-12-19）

### 改动
- 新增 `web/viewer/src/serieshome.ts`（71 行）：剧集首页 Hero、当前集卡片、未看/全部集列表、剧季列表与操作绑定。
- 新增 `web/viewer/src/seriesseason.ts`（53 行）：季页头部、本季全部剧集列表与单集操作。
- 新增 `web/viewer/src/seriesepisode.ts`（59 行）：单集页信息、媒体源信息、更多剧集与操作。
- `episodedetail.ts` 从 174 行降到 **13 行**，只保留 `renderSeriesRoute` 路由分发与 rerender 回调。

### 验证
- `npm run build -w viewer` 通过（`index-D9dYgJJq.js` 75.61 kB）。
- 9216 浏览器回归：《一世独尊》剧集首页 `.se-wrap`、标题、12 张 `.se-card` 正常；季页 `.se-ep-row` 165 行；单集页 `.se-ep-detail`、标题「第1集」正常；点返回季页按钮跳 `#/movie/.../season/1`；`window.__errs []`。

## Step 47 前台模块化：拆分 shell 的界面副作用（2026-12-19）

### 改动
- 新增 `web/viewer/src/shellui.ts`（44 行）：服务端登录表单提交与主题切换（`mma_theme`、系统主题监听）。
- 新增 `web/viewer/src/shellscroll.ts`（82 行）：顶部搜索弹层交互与自定义页面滚动条。
- `shell.ts` 从 169 行降到 **51 行**，保留 `CFG/LIBS`、`setCfg`、`renderTopDisk`、`ensureLibs`、`startRail` 与对外 re-export；通过副作用导入加载 `shellui`/`shellscroll`。

### 验证
- `npm run build -w viewer` 通过（`index-Bs0-KB6-.js` 75.61 kB）。
- 9216 浏览器回归：首页最新入库 20 张卡片；主题 `light → dark → light`；`#pageScroll`/`#pageScrollThumb` 存在；搜索弹层打开后点外部关闭；`window.__errs []`。

## Step 48 前台模块化：拆分 moviedetail（2026-12-19）

### 改动
- 新增 `web/viewer/src/moviedetailview.ts`（73 行）：影片详情 HTML 渲染（标签、版本列表、演员、剧照、类型/系列）、`movieResText` 与 `movieVtag`。
- 新增 `web/viewer/src/moviedetailbind.ts`（66 行）：播放、返回、版本切换、收藏/已看、海报/剧照灯箱事件绑定。
- `moviedetail.ts` 从 147 行降到 **43 行**，保留详情加载、剧集分支、`MV_STATE` 与初始化。

### 验证
- `npm run build -w viewer` 通过（`index-DVhED2hF.js` 75.86 kB）。
- 9216 浏览器回归：ADN-500 详情 `#kbPlay` 正常、标题正确、版本 1 个；收藏按钮切换并恢复；点海报打开 `.kb-light` 灯箱并关闭；点播放 `#pmodal` 打开；`window.__errs []`。

## Step 49 前台模块化：拆分 playlist（2026-12-19）

### 改动
- 新增 `web/viewer/src/playlistopen.ts`（91 行）：`PENDING` 状态、`playItem`、`startItem`、`openPlayer`、播放列表选项渲染与 `clearPending`。
- `playlist.ts` 从 145 行降到 **80 行**，保留 `PlaylistDeps`、`initPlaylist`、`playNext`、`closePlayer`，并重新导出 `playItem/openPlayer`。
- `initPlaylist` 同时初始化 `initPlaylistOpen(d)`。

### 验证
- `npm run build -w viewer` 通过（`index-BJ5sNtll.js` 75.92 kB）。
- 9216 浏览器回归：ADN-500 打开播放器 `#pmodal.show`、标题正确、`#pfile` 60 个选项、当前索引 20、1 个 video；切到下一项 → 标题 ADN-501、索引 21、仍 1 个 video；点 `#pclose` 关闭后 0 个 video；`window.__errs []`。

## Step 50 前台模块化：拆分 versions（2026-12-19）

### 改动
- 新增 `web/viewer/src/versionsinfo.ts`（48 行）：版本/剧集信息定位、剧集徽标与播放器标题。
- 新增 `web/viewer/src/versionsview.ts`（56 行）：字幕下拉、版本/剧集下拉渲染。
- 新增 `web/viewer/src/versionswitch.ts`（49 行）：`switchVersion` 切换版本/剧集与重新挂载。
- `versions.ts` 从 138 行降到 **32 行**，保留 `initVersions` 依赖装配与对外 re-export。

### 验证
- `npm run build -w viewer` 通过（`index-CyM7l5Sx.js` 76.16 kB）。
- 9216 浏览器回归：ADN-500 播放器标题正常、徽标「版本 · 默认ADN-500 · 共 1 个版本」、字幕下拉 2 项、切字幕仍 1 个 video；《一世独尊》播放 `ptitle`「一世独尊 · 第1集」、徽标「第1集Season 1 · 共 165 集 · S01E01」、`#pver` 165 个选项、1 个 video；`window.__errs []`。

## Step 51 前台模块化：拆分 homerail（2026-12-19）

### 改动
- 新增 `web/viewer/src/railcards.ts`（59 行）：首页/轮播卡片 HTML 生成与卡片点击、已看按钮绑定。
- `homerail.ts` 从 133 行降到 **80 行**，保留 `HomeRailDeps`、`initHomeRails`、`startHomeRails`、`loadRail`、继续播放刷新、最新入库标签、IntersectionObserver 懒加载与空库提示。
- `railcards.ts` 通过 `openFolderDetail` 参数接收文件夹详情回调，不反向导入 `homerail.ts`。

### 验证
- `npm run build -w viewer` 通过（`index-Clf1B2H6.js` 76.18 kB）。
- 9216 浏览器回归：首页最新入库 20 张卡片、标签「近一周新入库 11,076 部」；Hero 标题「大山雀副菌」；8 条轮播；点首张卡片跳 `#/movie/263d0605547c9abaab23f6bf3fa59766d92199f5`，详情 `#kbPlay` 正常；`window.__errs []`。

## Step 52 前台模块化：拆分 detail（2026-12-19）

### 改动
- 新增 `web/viewer/src/detailcommon.ts`（30 行）：文件夹库详情公共填充（标题、副标题、海报/背景、元信息、标签、简介、版本列表、路径）。
- `detail.ts` 从 120 行降到 **93 行**，保留 `openDetail`、`openFolderDetail`、`closeDetail`、`playDetailVersion` 与初始化；`fillDetailCommon(d, playDetailVersion)` 通过回调绑定版本播放。

### 验证
- `npm run build -w viewer` 通过（`index-DYZxtWnT.js` 76.18 kB）。
- 9216 浏览器回归：ADN-500 播放器就绪后点 `#pdetailBtn` → `#dmodal.show`、标题正确、1 个 `.dver`、7 行元信息、路径正确；点详情里的版本「播放」→ 详情关闭、`#pmodal.show`、1 个 video；`window.__errs []`。

## Step 53 前台模块化：拆分 enginemount（2026-12-19）

### 改动
- 新增 `web/viewer/src/enginebackends.ts`（41 行）：ArtPlayer/DPlayer/原生 video 三种播放器初始化。
- 新增 `web/viewer/src/engineevents.ts`（62 行）：进度恢复、`timeupdate`、`ended`、`error` 事件与转码回退；通过 `remount` 回调重新挂载。
- `enginemount.ts` 从 119 行降到 **31 行**，保留 `mountEngine` 前置清理、转码标记、字幕选择、调用后端与事件绑定、底部信息展示。

### 验证
- `npm run build -w viewer` 通过（`index-BOx6f1g4.js` 76.28 kB）。
- 9216 浏览器回归：ADN-500 标题正常、1 个 video、`#pfoot`「strm · 本地直读」；切「原生 video」`#pnative` 存在且 1 个 video；切回 ArtPlayer `.art-video-player` 存在且 1 个 video；`window.__errs []`。

## Step 54 前台模块化：拆分 library（2026-12-19）

### 改动
- 新增 `web/viewer/src/libload.ts`（66 行）：库缓存 `LIBCACHE`、`libRenderChrome`、`libLoadNext`、`libScroll` 与滚动加载监听；通过 `initLibLoad({ getDeps, getState })` 注入访问器。
- `library.ts` 从 112 行降到 **59 行**，保留 `LibraryDeps`、`initLibrary`、`renderLib` 与卡片点击处理。
- 修复拆分过程中 `LIBSTATE` 声明丢失、`getState` 被误调用、`LIBCACHE` 未导出三处引用错误。

### 验证
- `npm run build -w viewer` 通过（`index-DZiul8tZ.js` 76.41 kB）。
- 9216 浏览器回归：`#/lib/国漫` 60 张卡片、`#libSub`「81 部 · 已加载 60 部 · Emby 库」、面包屑「首页 / 国漫」；点「加载更多（剩余 21）」→ 81 张、`#libSub`「81 部 · 已加载 81 部 · Emby 库」、`#libMore`「已全部加载」；`window.__errs []`、`__bootErr []`。
- 至此按 ≤100 行口径的前台待拆文件全部拆完。

## 后台播放器全屏/Esc 修复（2026-12-19）

### 问题
后台媒体库详情播放（`web/admin/src/detail.ts`）仍使用 Artplayer 默认的网页全屏行为：`FULLSCREEN_WEB_IN_BODY` 默认 true，会把播放器节点搬到 `body`；Esc 退出后弹层/节点残留，出现黑屏加载圈、无法返回、无法缩回小窗。

### 改动
- 两处 Artplayer（`ART`、`AD_ART`）构造前设置 `Artplayer.FULLSCREEN_WEB_IN_BODY = false`，网页全屏留在 `#adPlayer` / `#pvideo` 容器内。
- `destroyArt` / `destroyAdArt` 先退出浏览器全屏与 `art.fullscreenWeb`，再销毁播放器。
- 全局 Esc 监听改为捕获阶段：全屏时先退出全屏；网页全屏时先退出网页全屏；否则关闭弹层。
- 后台播放器关闭 `autoMini` 与 `backdrop`，减少弹层内缩放/模糊带来的卡顿。

### 验证
- `npm run build -w admin` 通过（`index-BkSJiKKF.js` 105.24 kB）。
- 9216 `/admin#/emby` 打开媒体库条目：`#admodal.show`、`#adPlayer .art-video-player`、1 个 video、`#adFoot`「strm · 后台预览不写入播放记录」。
- 点击网页全屏：`.art-fullscreen-web` 生效，播放器父节点仍是 `#adPlayer`（未被搬到 body）。
- 第一次 Esc：退出网页全屏，弹层保持打开；第二次 Esc：关闭弹层并销毁播放器。
- `window.__errs []`。

## 首页轮播加载/播放结束返回刷新修复（2026-12-20）

### 问题
- 首页各库轮播依赖 `IntersectionObserver` 懒加载，快速滚动或回到首页时部分库一直停在「加载中…」。
- 启动流程 `await /api/config` 后才 `route()`；该接口偶发慢查询（实测 3.8–14s）会把整个首页渲染拖住。
- 播放器是从首页打开的弹层，URL 一直停在 `#/overview`；播放结束点「首页」时 hash 未变化，不会触发 `route()`，页面不刷新；关闭播放器也只刷新「继续播放」一条 rail。

### 改动
- `web/viewer/src/homerail.ts`：首页「继续播放 / 最新入库 / 所有库轮播」改为并发直接加载，去掉 `IntersectionObserver` 懒加载，避免卡在「加载中…」。
- `web/viewer/src/main.ts`：`/api/config` 改为后台加载，仅用于顶部磁盘条，不再阻塞 `route()` 首屏渲染。
- `web/viewer/src/home.ts`：暴露 `window.__mmaRefreshHome()`，在首页当前页重新渲染并恢复滚动位置。
- `web/viewer/src/playlist.ts`：`closePlayer()` 关闭后优先调用 `__mmaRefreshHome()`，让首页全部 rail 立即刷新。
- `web/viewer/src/router.ts`：导航点击当前相同 hash 时也主动调用 `route()`，解决在首页点「首页」不刷新的问题。

### 验证
- `npm run build -w viewer` 通过（`index-D2t8_aol.js` 76.39 kB）。
- 9216 桌面视口 1440×900 首屏 1.5s 内 Hero/继续播放/最新入库/8 个库 rail 全部出卡片，`加载中…` 计数 0；8 个库各 20 张卡。
- 在首页再次点击「首页」：`/api/home/*` 请求数 11 → 22，所有 rail 重新加载完成，无残留「加载中…」。
- 从详情页点「首页」：`/api/home/*` 请求数 11 → 22，首页立即刷新。
- 手动调用 `window.__mmaRefreshHome()`：`/api/home/*` 请求数 22 → 33，8 个库 rail 各 20 张卡。

## 播放卡顿重载后残留播放器/关闭仍有声音修复（2026-12-20）

### 问题
- 播放卡顿触发错误重载后，感觉“后面还有一个在播放”；关闭播放器后仍能听到播放声音，必须刷新页面才消失。

### 根因
- ArtPlayer 自带异步重连：`video:error` 后等待 1 秒再把 `art.url` 写回旧 `<video>`（最多 5 次）。我们的 `engineevents.ts` 同时在 `error` 时 `remount`，旧 ArtPlayer 被销毁后其重连定时器仍会执行，把 src 写回已经脱离 DOM 的旧 `<video>`；旧视频带着 `autoplay=true`，继续在后台播放音频。
- `destroyPlayer()` 只清理当前 `CUR` 和 `body > .art-video-player`，无法找到已经脱离 DOM 的旧 `<video>`。
- `closePlayer()` 在 `#pmodal` 没有 `show` 时直接 return，不执行销毁，残留媒体不会被清理。

### 改动
- `web/viewer/src/enginebackends.ts`：创建 ArtPlayer 前设置 `Artplayer.RECONNECT_TIME_MAX = 0`（关闭内置异步重连，由我们自己的 error 处理统一 remount）、`REMOVE_SRC_WHEN_DESTROY = true`；所有引擎（ArtPlayer/DPlayer/原生 video）创建后登记媒体节点，销毁时先 `pause()`、`autoplay=false`，再销毁并停掉媒体。
- `web/viewer/src/enginecore.ts`：新增 `trackMedia()` / `stopMedia()`，用 `Set` 记录创建过的所有 `<video>`；`destroyPlayer()` 统一暂停、清空 src、`load()` 所有已登记节点，并兜底清理 `#pvideo` 与 `body > .art-video-player` 内的媒体节点；销毁旧播放器前先暂停旧 video。
- `web/viewer/src/playlist.ts`：`closePlayer()` 不再因 `#pmodal` 缺少 `show` 直接返回；只要存在播放器/当前媒体就执行销毁清理。

### 验证
- `npm run build -w viewer` 通过（`index-DmRd7L5N.js` 77.00 kB）。
- `CGO_ENABLED=0 go build -o /tmp/mma-v2-playfix2 ./cmd/mma` 通过，部署到 9216，`/healthz {"ok":true}`。
- 浏览器 9216 播放 ADVNSR-009：`Artplayer.RECONNECT_TIME_MAX=0`、1 个 video；派发 `error` 触发 remount 后 3 秒：旧 video `isConnected=false`、`paused=true`、`autoplay=false`、`src=""`，当前仍只有 1 个新 video，`__errs []`。
- 点击 `#pclose` 关闭后：页面 `video` 数量 0，旧 video 保持 `paused=true`、`src=""`，`#pmodal` 移除 `show`，`__errs []`。

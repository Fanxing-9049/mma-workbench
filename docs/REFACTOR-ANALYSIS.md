# MMA 全面分析与重构建议（2026-12-21，基于 V1.02.5）

> 只做分析，未改代码。数据来自 `/vol1/hermes/releases/mma-v2`（HEAD `d6baab3`，tag `v1.02.5`）。

## 1. 现状快照

| 项 | 数值 |
|---|---|
| 后端 | Go 1.22，单包 `internal/server`，生产代码 **19,842 行 / 643 个函数**，测试 13 个文件 **4,943 行 / 71 个测试**，语句覆盖率 **58.8%** |
| 后端最大文件 | `emby_compat.go` 3017、`rbac.go` 1993、`routes.go` 1527、`catalog_media.go` 1492、`emby.go` 1339、`catalog.go` 1237、`webhook.go` 999、`gaps.go` 900、`catalog_scan.go` 863 |
| 依赖 | 仅 6 个直接依赖：fsnotify、x/crypto、x/sys、x/text、yaml.v3、modernc.org/sqlite（纯 Go，CGO=0） |
| HTTP 面 | 92 个路径 / 53 个 `handle*`；`handleGet` 单函数 420 行；`routes.go` 104 个 `case` |
| 前端 | Vite 6 + TS 5.6；viewer 47 个 TS 文件、admin 15 个、shared 5 个；共 **7,033 行 TS + 1,286 行 CSS** |
| 前端类型 | **59 / 62 个 TS 文件带 `@ts-nocheck`**（viewer 46/47，admin 13/15）；`innerHTML` 159 处 |
| 数据契约 | 后端 `map[string]any` 出现 924 次；错误响应两种形状并存（`{"error":...}` 209 处，`{"ok":false,"error":...}` 31 处） |
| 并发状态 | `Server` 结构体 100+ 字段、32 个锁/缓存字段；`Catalog` 16 个锁；`gaps.go` 有 6 个包级全局（`gapServer`、`gapBatchJobs/Order/Seq` 等） |
| 错误处理 | 生产代码 `_ =` 199 处、`_, _ =` 112 处（大量 SQL Exec 忽略错误） |
| 存储 | 单个 `mma_catalog.db` **同时**是状态库（users/session_token/audit_log/webhook_delivery）和可重建索引库（item/media_file/…），还存用户数据（media_user/play_progress/play_history/item_user/notification） |
| 流程 | GitHub Actions CI + Release、`scripts/release.sh`、GHCR 多架构镜像、V1.02.1→V1.02.5 已发布 |

### 关键代码事实
- `stateDBPath()` 直接返回 `cfg.CatalogDB`（`rbac.go:232`）——账号、会话、审计、Webhook 投递记录和 catalog 索引在同一文件。
- 路由、鉴权白名单、权限映射三处各自手写：`routes.go` 的 `switch`、`authMiddleware` 的路径分支（`rbac.go:899+`）、`routePermission` 的 `case`（`rbac.go:689`）。
- catalog 写入被 `Catalog.writeMu` 全局串行化；扫描、watcher、用户已看/收藏、进度都走这把锁。
- 前端不是组件化，而是 46 个 viewer 小模块通过 `initX({...deps})` 把 getter/setter 注入到模块级 `let` 状态里；页面结构靠模板字符串 + `innerHTML` 拼接。
- 大函数集中在协议/媒体层：`handleGet` 420 行、`indexFolder` 294 行、`embyItemsList` 138、`embyAction` 134、`embyItemDetail` 125、`handleEmbyCompat` 123、`embySessionProgress` 115。
- 没有 `-race` 的 CI 步骤；没有浏览器端 e2e 自动化（移动端/播放器错误链路是人工脚本验证）；没有 pprof/debug 端点（上一轮 watcher 风暴卡死时只能靠 `/proc/*/wchan` 与日志推断）。

## 2. 主要问题（按根因）

### P0-1 数据职责混淆：可丢弃索引与不可丢状态共用一库
- catalog 设计原则是“可丢弃、文件系统是事实来源”，但 users/sessions/audit/webhook/userdata 全在同一 DB。
- `cleanupDeletedMedia` 会随条目软删除级联删除 `media_user` / `play_progress` / `play_history`；误扫、路径变更、重建索引都可能抹掉用户观看数据。
- VACUUM、备份、迁移、恢复都同时影响账号与索引；schema 迁移（`addStateColumn`）与 catalog 迁移混在一起。
- 所有写共用一把 `writeMu`，大库扫描/回填时 API 写请求排队；modernc sqlite 在 btrfs 上 fsync 慢，会放大停顿。

### P0-2 单体包 + 巨型 Server/Catalog + 包级全局状态
- 19.8k 行全在 `package server`，HTTP 解析、SQL、业务规则、缓存、外部进程管理混在同一函数。
- `Server` 上 30+ 个 `xxxMu/xxxCache` 字段，各自 TTL、各自失效逻辑；失效靠 `homeCachesClear()` 手工点名，新增缓存极易漏。
- `gaps.go` 的 `gapServer`、`gapBatchJobs`、`gapSnap` 等是进程全局，不是 `Server` 成员：多实例测试/并发测试互相污染。
- 并发正确性靠纪律而非结构，锁顺序（writeMu → libIDMu → statusMu 等）没有文档化约束。

### P0-3 路由/鉴权/权限三套手写清单漂移风险
- 新增接口要同时改 3 处；漏改会导致未鉴权或权限过宽（安全问题）或权限过严（功能坏）。
- 路由匹配是手工 `switch` + 字符串前缀判断，缺少统一的方法/参数/错误处理/审计/限流中间件。
- 没有机器可读的 API 契约，前后端靠 `map[string]any` 与人工对齐。

### P0-4 前端无类型、字符串模板、全局闭包状态
- 59/62 文件 `@ts-nocheck`，`tsc --noEmit` 实际只检查了类型声明文件，CI 的“typecheck”是形式上的。
- 159 处 `innerHTML`：转义靠每个调用点自觉，漏一处就是 XSS；DOM 事件用 `onclick =` 手工绑定，生命周期无人管理。
- viewer 拆成 46 个 20–90 行的小文件，却共享模块级 `let` 状态与 `initX(deps)` 注入，阅读要跨十几个文件；与“模块化”目标相反，只是把大文件切碎。
- 前后端字段无共享类型；后端改字段名前端运行时才炸（例如 DateCreated 那次就是运行时才发现）。

### P1-1 媒体/协议层复杂且集中
- `emby_compat.go` 3017 行一个文件承担列表/详情/播放/会话/图片/进度/用户状态/搜索等全部 Emby 协议；`emby.go` 又有一套旧 DTO 与动作逻辑，存在两套相似实现。
- ffmpeg 转码/HLS 会话/proxy 流式转发/SSRF 校验各自为战，进程生命周期、并发上限、超时与清理分散在 `transcode.go`、`proxy.go`、`emby_compat.go`。
- 协议兼容语义靠大量测试和注释维持，没有“DTO 类型 + 序列化契约”层。

### P1-2 错误处理、日志与可观测性
- 199 处忽略错误；错误响应两种 JSON 形状；HTTP 状态码语义不统一。
- 日志是 `log.Printf` 文本 + 轮转，无 request id、无结构化字段、无耗时分布；只有 `[slow]` 一条线索。
- 无 `/debug/pprof`（受鉴权保护）与运行时指标，排障只能看进程状态和日志。

### P1-3 配置与运行时状态
- `Server.cfg Config` 值拷贝 + `configStore` 写回 + 环境变量覆盖 + 状态 DB 里的 system 设置并存，优先级与热更新路径分散。
- 没有配置 schema 校验/版本号；YAML 写回是手工原子写；密钥（webhook secret、入站 token、Emby key）在配置/DB 中明文存储（仅接口返回时掩码）。
- 历史兼容包袱：`/api/emby/*`、`/emby/*`、`/api/*` 三套路径与 v1 兼容逻辑混在同一个 handler 层。

### P1-4 测试结构
- 71 个测试、58.8% 覆盖率；`emby_compat_test.go` 856 行是大头，catalog 写路径/错误分支覆盖偏低。
- 测试都建完整 `Server`，慢（全量约 45–80s），且没有 `-race` 门禁；并发问题无法在 CI 暴露。
- 无 e2e（浏览器/播放器）、无契约快照测试、无 fuzz（URL/ID/JSON 解析边界）。

## 3. 目标架构建议

保持“单二进制、单进程、Go 后端 + 独立构建的 SPA 前端、CGO=0”不变，拆的是内部边界而不是部署形态。

```
cmd/mma/                  仅装配与启动
internal/
  config/                 typed Config、校验、版本迁移、env/YAML 合并
  store/                  持久状态库 mma_state.db（users/sessions/audit/webhook/settings/userdata）
  catalog/                可重建索引库 mma_catalog.db（scan/watcher/query/stats）
  media/                  probe、transcode、HLS、stream proxy、ffmpeg 进程管理
  emby/                   Emby 协议兼容层（DTO 用结构体 + 显式 json tag）
  mdc/                    MDCNG 适配与任务查询
  notify/                 SSE 事件环 + webhook 投递 + TG
  auth/                   RBAC、会话、限流
  httpapi/                路由注册表、中间件、统一响应/错误、审计
web/
  viewer/ admin/ shared/  strict TS + 组件框架
```

关键设计：
1. **路由注册表**：`type Route struct{ Method, Pattern string; Auth bool; Perm string; Handler http.HandlerFunc }`，`httpapi.Register` 是唯一真相，鉴权/权限/审计/限流由中间件链自动生效；路由表可导出为 JSON/OpenAPI 供前端生成类型。
2. **两个数据库**：
   - `mma_state.db`：用户、会话、审计、Webhook 投递、system 设置、用户观看数据（已看/收藏/进度/历史）。
   - `mma_catalog.db`：library/item/media_file/subtitle/artwork/FTS，可随时删除重建；通过 `public_id` + 文件相对路径与状态库关联，不再用自增 `media_file_id` 作为跨库外键。
   - 迁移脚本一次性把现有状态表与用户数据搬到 state 库，保留备份；`PRAGMA user_version` 管理 schema 版本。
3. **按领域拆服务对象**：`CatalogService`、`UserDataService`、`MediaService`、`EmbyService`、`NotifyService`，各自持有自己的状态与锁；禁止包级全局；缓存集中为 `cache.TTL` + singleflight 封装，失效走事件/版本号而不是手工 `homeCachesClear`。
4. **写入模型**：每个 DB 一个写队列（或单写连接），扫描/回填按批提交并让出；`context.Context` 贯穿请求、ffmpeg、上游 HTTP 与扫描，取消即停。
5. **统一响应**：成功 `{ok:true,data:...}` 或直接 DTO；失败 `{ok:false,error:{code,message,details}}`；HTTP 状态码规范；中间件统一 recover + request id + 结构化日志（`slog` JSON）。
6. **前端**：Vue 3 + TypeScript + Vite + Pinia + vue-router（history 模式）或 React 等价方案；API 客户端由后端 DTO 生成/手写严格类型；禁止 `@ts-nocheck`、默认禁用 `v-html`；删除字符串模板拼 DOM；播放器封装为独立组件（ArtPlayer/DPlayer/native 后端统一接口，现有 `enginecore/engineevents` 逻辑可保留重写为 TS 类）。
7. **测试**：每包单测 + `httptest` 集成 + API 契约快照（golden JSON）+ `go test -race` CI 门禁 + Playwright 冒烟（登录/首页/详情/播放器打开/错误提示/后台关键页）+ 大库扫描基准。
8. **运维**：保留单二进制 embed、Docker 多架构、release.sh；加受保护 `/debug/pprof`（仅 owner/localhost）、`/api/metrics`（可选）；日志轮转沿用。

## 4. 迁移路线（建议分 5 步，每步可独立发布、API 保持兼容）

| 阶段 | 内容 | 产出/验收 | 粗估 |
|---|---|---|---|
| 0 基线冻结 | 标记 v1.02.5 为重构前基线；补 `-race` CI（先只跑非 Emby 包或缩短用例）；导出当前 API 路径/响应快照作回归基线 | 基线标签 + 契约快照 | 0.5–1 天 |
| 1 地基 | 拆 `mma_state.db` 与 `mma_catalog.db`（迁移+备份+回滚）；`config` 包与校验；`httpapi` 路由注册表替换三套手写清单；统一响应/错误/日志中间件 | 账号与索引物理分离；路由单表；测试全绿 | 3–5 天 |
| 2 领域拆分 | 拆 `catalog`（扫描/watcher/查询/统计）、`auth`、`notify`、`mdc`、`userdata` 包；消灭 `gaps.go` 等包级全局；写队列 + 分批提交；上下文取消 | `internal/server` 消失；并发测试可多实例 | 5–8 天 |
| 3 媒体与协议 | 拆 `media`（probe/transcode/HLS/proxy/ffmpeg supervisor）与 `emby`（typed DTO、handler 拆分、会话与进度）；合并 `emby.go`/`emby_compat.go` 重复逻辑 | 协议回归测试全绿；长测脚本通过 | 4–7 天 |
| 4 前端重写 | 新框架工程接管 viewer（首页/详情/剧集/播放器/搜索/收藏）→ admin（媒体库/查缺补漏/设置/用户/日志/Emby）；生成 API 类型；移除 `@ts-nocheck` 与 `innerHTML`；Playwright 冒烟 | 前后端完全分离；严格类型；e2e 通过 | 6–10 天 |
| 5 收口 | 性能与安全复测（大库扫描、watcher 风暴、SSRF、CSP、密钥存储）；删除 v1 兼容残留；发布 V2.0.0 | 基准报告 + 发布 | 2–3 天 |

每阶段都保持 `/api/*` 与 `/emby/*` 行为不变，前端可继续用旧构建直到阶段 4 切换。

## 5. 需要拍板的决策

1. **前端技术栈**：Vue 3（推荐，模板接近现有 HTML、生态轻）还是 React；或继续原生 TS 但强制严格类型（成本更高、收益更低）。
2. **用户数据迁移**：是否同意把已看/收藏/进度/历史从 `mma_catalog.db` 迁到独立 `mma_state.db`（推荐，一次性迁移 + 备份）。
3. **兼容边界**：`/api/emby/*` 内部接口与旧字段是否允许在 V2 清理，还是永久兼容？Emby 协议兼容层（`/emby/*`）保留是明确需求。
4. **重构节奏**：按上面 5 阶段逐个验收发布，还是先做阶段 1+2（后端地基）再评估前端？
5. **单进程边界**：继续保持单二进制单进程（推荐）；是否需要多实例/横向扩展（会影响 SQLite 与 watcher 设计）。
6. **旧 `/api/*` 兼容期**：前端切换期间是否允许新旧 API 并行（建议允许，统一走 `/api/v2` 或内容协商）。

## 6. 不重构的代价（现状风险）

- 每次加功能都要动巨型 `Server`/`Catalog` 的锁与缓存，回归面大；watcher/扫描类问题只能靠线上日志定位。
- 索引维护（清理/重建/VACUUM）随时可能影响账号或观看记录。
- 前端无类型，后端字段变更靠运行时发现；`innerHTML` 是持续的安全负债。
- 并发问题没有 `-race` 门禁，偶发数据竞争难以复现。

## 7. 阶段 1 落地记录（commit 9a9174d）

- 配置：`storage.state_db`（默认 `DataDir/mma_state.db`，env `MMA_STATE_DB`）；`config.Validate()` 拒绝非法端口、空 data_dir、`state_db == catalog_db`。
- 状态库拆分：`ensureAuthStore` 打开 `mma_state.db`；`migrateLegacyState` 从旧 `mma_catalog.db` 一次性复制 users/role/permission/role_permission/library_access/session_token/audit_log/webhook_delivery 与 `meta` 的 `schema_version`/`owner_user_id`，旧表保留可回滚；`catalog_meta` 键不迁移。
- 跨库引用：`library_access` 与 catalog `library` 改为在 Go 层合并（`library_ref.go`），不再跨库 join；`adminLibraries`、`adminUserMap`、`adminUserLibraries`、`allowedLibrariesForUser` 已改造；`library.public_id` 迁移只作用于 catalog 库。
- Emby ServerId 改由 `catalogDBPath()` 派生，拆分后客户端无需重新登录。
- 路由表：`routes_table.go` 的 `apiRouteTable` 统一声明 method/path/权限/公开属性；`routePermission` 与 `authMiddleware` 的公开路由都查表；`TestAPIRouteTableCoversHandlers` 用 AST 扫描 `handleGet`/`handlePost` 防止漂移。
- 日志：每请求 `X-Request-Id`，panic/5xx/慢请求日志带 `rid=`。
- CI：新增 `Go race detector` job（`CGO_ENABLED=1 go test -race ./...`），与 vet/test/build、前端构建一起通过。
- 真实数据干跑（catalog 只读，state 写临时目录）：`migrated 1 users`，146 sessions / 162 audit，state meta 仅 `owner_user_id`、`schema_version`。
- 待办（阶段 2）：用户观看数据（media_user/item_user/play_progress/play_history）迁出 catalog；统一响应包络与 slog 结构化日志；handler 注册化拆分。


## 8. 阶段 2 落地记录（用户数据迁出 + 去包级全局）

目标：把不可丢的用户数据从可重建的 catalog 索引库搬到 `mma_state.db`，并消灭 `gaps.go` 的包级全局。

### 8.1 用户数据归属状态库
- 新文件 `internal/server/userdata.go`：`userDataSchema`（`play_progress`/`play_history`/`item_user`/`media_user` 及索引）、`userDataTables`、`migrateLegacyUserData`、`userDB()`、`userQueryMaps()`、`catItemRowsByIDs()`、`deleteUserDataForFiles()`、`libAllowed()`。
- `ensureAuthStore` 现在依次执行：`rbacSchema` → `userDataSchema` → `migrateLegacyState` → `migrateLegacyUserData` → seed → `ensureOwnerLocked` → `migrateDefaultUserData(st.db, ownerID)`。`migrateLegacyUserData` 独立于账号迁移，靠“状态库四张表全空 + 旧库存在 play_progress 表”判定，一次性把旧行拷入并保留旧行供回滚；`migrateDefaultUserData` 的 `default` → owner id 改写在状态库上执行。
- 所有读写改走状态库：`catalogDetail`/`catalogPlay`/`catalogProgressSave`/`catalogAction`/`catalogRecomputeEpisodeItemPlayed`/`embyMovieUserData`/`embyEpisodeUserDataFiles` 以及会话进度、收藏、推荐等。
- 三条复杂跨库 join 改为“状态库取用户行 → `catItemRowsByIDs` 分批取 catalog 条目 → Go 层合并/排序/过滤/分页”：
  - `catalogPlayHistory`：`play_history` 行 + catalog 行，`total/today` 在过滤后统计。
  - `catalogFavorites`：`item_user favorite=1` + catalog 行，标题/编号模糊匹配在 Go 层（大小写不敏感），按收藏时间/入库时间排序。
  - `catalogHomeContinue`：`play_progress` 取每条目最新一条 + 排除 `item_user.played=1`，按更新时间排序。
  - `embyResume` / `embyNextUp` / `embyFavoriteItems` / `embyRecommendations` 同样改为状态库行 + catalog 行合并；`catItemRowsByIDs` 附带 `ec`（剧集文件数）供推荐过滤电影。
- 写串行化：`Server.userWriteMu` 串行化 `catalogProgressSave`/`catalogAction`/`deleteUserDataForFiles` 对状态库的写入；读仍并发（WAL + busy_timeout）。
- 索引清理：`cleanupDeletedMedia` 与 `catalog_scan.go` 的 `deleteItemMediaFilesTx` 不再在 catalog 事务里删用户表，而是收集被硬删的 `media_file.id`，事务提交后调用 `deleteUserDataForFiles`。旧 catalog 表仍保留但不再写入（只供回滚）。
- 测试：`TestUserDataWritesLandInStateDB`（写入落在状态库、旧 catalog 表为 0、按文件清理生效）、`TestStateDBMigratesFromLegacyCatalogDB` 扩展（四张表迁移 + `default`→owner 改写 + 旧行保留）。

### 8.2 去 gaps.go 包级全局
- 新增 `gapStore`（`snapMu/cur/refreshing/again`、`buildMu`、`tablesMu/tablesReady`、`itemsMu/items`、`batchMu/batchJobs/batchOrder/batchSeq`），作为 `Server.gap` 字段；`gapCacheClear`/`gapTriggerRefresh`/`gapDoRefresh`/`gapBuildSnapshot`/`gapGetSnapshot`/`gapIsRefreshing`/`gapStats`/`gapItemsCachePut`/`gapBatchUpdate`/`gapBatchPruneLocked` 全部改为 `*Server` 方法。
- 删除 `gapServer/gapServerMu`、`currentGapServer()`、`setGapServer()`，后台刷新直接使用触发它的 `s`；`handleGapStats`/`handleGapItems` 不再设置全局。
- 测试：`TestGapStateIsPerServer`（两个 Server 的批量任务互不可见）。

### 8.3 真实数据只读干跑
- 新二进制 `/tmp/mma-phase2`，scratch 配置 `catalog.enabled=false`、`catalog_db` 指向真实库（只读 attach）、全新 scratch `mma_state.db`：
  `[state] migrated 1 users ...`、`[state] migrated 650 user-data rows ...`（play_progress 2 / play_history 38 / item_user 28 / media_user 582，与旧库一致，owner 键已改写）。

### 8.4 阶段 2 剩余（下一步）
- 领域包拆分：`store/catalog/media/emby/mdc/notify/auth/httpapi`（当前仍为单包，`Server` 字段仍偏多）。
- 统一响应包络（`{"ok":false,"error":...,"code":...}`）与 `slog` 结构化日志。
- 扫描写队列 / 分批提交 / `context` 贯穿；其余缓存（codecCache、emby 缓存）按需归位。


## 9. 阶段 2 第二批：slog 结构化日志 + 统一错误包络

- 新增 `internal/server/logging.go`：
  - `setupLogging()` 在 `New()` 首行调用，安装进程级 `slog`；`MMA_LOG_FORMAT=json` 输出 JSON 行（默认 text），`MMA_LOG_LEVEL=debug` 降级。
  - `slogWriter` 接管 stdlib `log` 输出：`[error]`/`[panic]` → Error，`[slow]` → Warn，其余 Info。已有 60 余处 `log.Printf` 无需改动即走 slog；`warnf` 改为 `slog.Warn`。
  - `writeErr(w, code, msg)` 统一错误体 `{"ok":false,"error":msg}`，保留 `error` 字符串兼容前端。
  - `routes.go` 的 panic/5xx/慢请求日志改为 `slog.Error/Warn` + 结构化字段（method/path/status/duration_ms/rid）。
- 机械替换 228 处 `writeJSON(w, code, map[string]any{"error": expr})` 为 `writeErr(w, code, expr)`；其余 54 处多字段错误响应本来就是 `{"ok":false,"error":...}` 形状。
- 测试：`TestWriteErrEnvelope`、`TestSlogWriterRoutesLevels`（error/slow/plain 映射到 ERROR/WARN/INFO 且输出为 JSON）。
- 干跑：`MMA_LOG_FORMAT=json` 启动输出 JSON 行（含 version/config/features/listening）。
- 阶段 2 剩余：领域包拆分、扫描写队列/分批提交/context 贯穿、其余缓存（codecCache、emby 列表缓存）归位。


## 10. 阶段 2 第三批：context 贯穿 + 扫描可中止 + 死代码清理

- `fetch` → `fetchCtx(ctx, ...)`；`doRequest` → `doRequestCtx(ctx, ...)`（旧签名保留为 Background 包装，调用方无需改动）。
- 媒体代理链路贯穿请求 context：`strm302LocationCtx`/`strm302LocationCachedCtx`、`cdnOpenCtx`，`handleEmbyMedia` 全部传 `r.Context()`；客户端断开时上游 CDN 请求随之取消，代理循环退出。后台调用（media_probe、hls 会话）继续用 Background 包装。
- 扫描可中止：`Catalog.stopCh` + `scanStopped()`/`stopScans()`（`sync.Once` 幂等）；`scanLibrary`/`scanFolder` 的 `filepath.Walk` 回调在目录边界检查并 `filepath.SkipAll`，中止后跳过 reconcile/fts/stat；`Server.Close` 先 `stopScans()` 再关库，避免关机时刷 “database is closed”。
- 清理死代码：删除未使用的 `codecCache`/`codecInfo`/`probeMediaCodec`（最后一个可变包级全局），保留 `ffprobeBin`/`ffmpegBin`。
- 测试：`TestEmbyMediaProxyCancelsUpstreamOnClientGone`（客户端取消 → 上游请求 context 取消且 handler 返回）、`TestFetchCtxHonoursCancellation`、`TestCatalogStopScansIsIdempotent`。
- 阶段 2 剩余：领域包拆分（store/catalog/media/emby/mdc/notify/auth/httpapi）、单写队列替换 writeMu、Emby 列表缓存按 Server 归位。


## 11. 阶段 2 第四批：抽出 `internal/httpapi`（领域包拆分的第一个切片）

- 新包 `internal/httpapi`：`WriteRaw`/`WriteJSON`/`WriteAny`/`WriteText`/`WriteBytes`/`WriteErr`、`RawJSON`、`NewRequestID`/`WithRequestID`/`RequestID`、`Wrap` 外层中间件（请求 id、安全响应头、statusCapture、5xx/慢请求 slog）全部迁入。
- `server/routes.go` 只保留薄别名（`writeJSON` 等一行转发、`type rawJSON = httpapi.RawJSON`、`requestIDFromContext`），所有现有调用点零改动；`Handler()` 变为 `httpapi.Wrap(s.authMiddleware(h))`，panic 恢复与 Emby 兼容路由留在 server 内层。
- `server/logging.go` 的 `writeErr` 改为转发 `httpapi.WriteErr`，删掉未使用的 `errText`。
- 测试：`internal/httpapi/httpapi_test.go`（`TestWrapSetsRequestIDAndHeaders`、`TestWriteJSONRawAndErr`）；server 全量测试通过（50.1s），`go vet` 干净。
- 下一批拆分候选：`internal/auth`（会话/登录限流/RBAC 存储边界）→ `internal/store`（SQLite 打开与迁移）→ `internal/catalog`。


## 12. 阶段 2 第五批：抽出 `internal/auth`（令牌 + 登录限流）

- 新包 `internal/auth`：
  - `token.go`：`CookieName`、`NewSessionToken()`、`HashToken(tok)`（sha256 hex）。
  - `limiter.go`：`Limiter` 零值可用（自带 mutex 与惰性 map）、`ClientIP(r)`、`Key(r, username)`、`Blocked/Failed/Succeeded`；阈值常量 `LoginMaxFails/LoginWindow/LoginBlockTime`；仅信任来自 loopback 代理的 X-Forwarded-For/X-Real-IP 语义原样保留。
- `server`：`Server.loginMu`/`loginFails` 换成值字段 `loginLimit auth.Limiter`（Server 字面量构造的测试无需初始化）；`loginlimit.go` 只保留请求适配、审计和 429 响应；`auth.go` 的 `authCookieName`/`newSessionToken`、`rbac.go` 的 `sessionHash` 改为转发 `internal/auth`。
- 测试：`internal/auth/auth_test.go`（`TestLimiterBlocksAfterMaxFails`、`TestClientIPTrustsLoopbackProxyOnly`、`TestTokenRoundTrip`）；server 全量测试通过（48.4s），`go vet` 干净。
- 下一批拆分候选：`internal/store`（SQLite 打开/迁移/状态库路径）或 `internal/catalog`（扫描与查询）；或者先做单写队列 + Emby 缓存归位。


## 13. 阶段 2 第六批：抽出 `internal/store`（SQLite 打开 + 路径解析 + 旧状态迁移）

- 新包 `internal/store`：
  - `ResolveCatalogPath` / `ResolveStatePath`（`DataDir`/`CatalogDB`/`StateDB` 回退顺序不变）
  - `OpenRW`（busy_timeout 8000 + WAL + synchronous NORMAL + MaxOpenConns 4）、`OpenRO`（mode=ro + busy_timeout 5000 + MaxOpenConns 4）、`FileExists`、`EnsureDir`
  - `MigrateLegacyState(db, legacy, statePath)` 与 `SharedTableColumns`（原 `state_migrate.go` 全部逻辑迁入，旧行保留可回滚、catalog meta 键不复制）
- `server`：`catalogDBPath`/`stateDBPath`/`fileExists` 变一行转发；`ensureAuthStore`、`ensureCatalog`、`openRO` 改用 `store.EnsureDir`/`OpenRW`/`OpenRO`；`state_migrate.go` 只剩调用 `store.MigrateLegacyState` 的包装；`userdata.go` 用 `store.SharedTableColumns`。
- 测试：`internal/store/store_test.go`（`TestResolvePaths`、`TestOpenRWAndRO`、`TestMigrateLegacyState` 验证只迁状态表、catalog meta 不泄漏、二次运行幂等）；全量测试通过（server 54.9s），`go vet` 干净。
- 下一批拆分候选：`internal/catalog`（schema/查询/扫描）；或者转去单写队列 + Emby 缓存归位。


## 14. 阶段 2 第七批：抽出 `internal/catalog`（schema DDL + 迁移 + 命名/集数解析）

- 新包 `internal/catalog`：
  - `schema.go`：`SchemaBase` / `SchemaFTS` / `FtsVersion` / `DerivedVersion`、`TableHasColumn`、`AddColumn`、`EnsureV2Schema`（幂等补列/建索引/版本判定）、`BackfillDerived`（回填 series_key/season_no/episode_no）。
  - `naming.go`：`SeriesKey` / `SeriesTitle` / `SeriesKeyForItem`、`IsSeasonFolderName`、`FolderSeason`、`SeasonRank`、`EpisodeInfo`、`EpisodeInfoLoose` 以及四个集数正则。
- `server`：删除 `catalog_migrate.go`，新增 `catalog_alias.go` 薄转发；`catalog.go`/`catalog_scan.go`/`catalog_media.go` 删掉迁走的常量、正则和函数，现有调用点不动。
- 测试：`internal/catalog/catalog_test.go`（系列键去季后缀、4 种集数格式、`EnsureV2Schema` 两次运行幂等且正确回填 item/media_file）。
- 全量测试通过（server 60.4s），`go vet` 干净。
- 下一批拆分候选：`internal/catalog` 继续迁查询层（`queryMapsDB`、`items` 等）或转去单写队列 + Emby 缓存归位。


## 15. 阶段 2 第八批：`internal/catalog` 查询原语（HashID / QueryMaps / 行映射 / 库过滤）

- `internal/catalog/query.go`：`HashID`（sha1 "cat|lib|rel"）、`QueryMaps`（行转列 map，[]byte→string）、`MapInt64`/`MapInt64Must`/`MapStr`、`AppendAllowedLibFilter`（nil 不限、空集合 `1=0`、排序占位符）。
- `server`：`catalogHashID`、`queryMapsDB`、`mapInt64`/`mapInt64Must`/`mapStr`、`appendAllowedLibFilter` 全部变 `catalog_alias.go` 一行转发；`catalog.go` 删掉 sha1/hex 依赖。
- 测试：`internal/catalog/query_test.go`（HashID 稳定性、QueryMaps+Map 取值、允许库过滤三态）。
- 全量测试通过（server 60.3s），`go vet` 干净。
- 下一批候选：Emby 列表缓存按 Server 归位 / 单写队列，或继续拆 `internal/catalog` 的 items 查询与缓存。


## 16. 阶段 2 第九批：items 查询与结果缓存迁入 `internal/catalog.Reader`

- `internal/catalog/items.go`：`Reader`（db + 30s 结果缓存 + generation 防陈旧回填 + 行装饰回调）、`NewReader(db, decorate)`、`Items(lib, filter, term, page, size, allowed)`、`Invalidate()`；FTS/短词 LIKE、CROSS JOIN 提示、单页聚合计数逻辑原样保留。
- `server`：`Catalog` 去掉 `itemsCacheMu/itemsCache/itemsGen/catalogItemsCacheEntry`，换成 `q *catalog.Reader`；`ensureCatalog` 打开库后创建 Reader，decorate 传 `c.catalogItemMap`（MDC 状态合并在 server 侧不变）；`items()` 与 `invalidateItemsCache()` 变转发。
- 测试：`internal/catalog/items_test.go` `TestReaderItemsCachesAndInvalidates`（缓存命中返回旧 total，Invalidate 后看到新行）。
- 全量测试通过（server 54.5s），`go vet` 干净。


## 17. 阶段 2 第十批：Emby/webhook 全局状态归位 + overview 下沉

- 核对 Emby 列表缓存：`embyCache`/`libTypes`/`embyInflight`/`embyToken` 早已是 `Server` 字段（非包级），本批无需搬迁。
- 最后一个可变包级全局 `webhookClient` → `Server.webhookClient`（`initHTTPClients` 里用 `newWebhookClient()` 初始化；`webhookPost` 对零值 Server 仍有兜底构造，重定向禁用与 8s 超时语义不变）。
- `Catalog.overview()` 下沉为 `catalog.Reader.Overview()`（`internal/catalog/overview.go`），server 保留薄转发；nil/未就绪时返回零值结构。
- 测试：`internal/catalog/overview_test.go` `TestReaderOverview`（停用库不计入、合计正确）。
- 全量测试通过（server 48.4s），`go vet` 干净。
- 阶段 2 剩余：单写队列替换 `writeMu`、`internal/media`/`internal/emby` 等剩余领域拆分。


## 18. 阶段 2 第十一批：`store.WriteQueue` 替换 catalog `writeMu`

- `internal/store/writequeue.go`：`WriteQueue`（零值可用；FIFO token 通道按到达顺序交接写权，避免长扫描事务饿死小写入；`Lock/Unlock/Do/Pending`）。
- `Catalog.writeMu sync.Mutex` → `wq store.WriteQueue`，全仓 `c.writeMu.*` → `c.wq.*`（catalog.go / catalog_scan.go / media_probe.go / notify.go），调用点语义不变（仍是同步临界区，不改变事务边界）。
- 测试：`internal/store/writequeue_test.go`（16 协程互斥最大并发=1、Do 错误透传、FIFO 获取顺序）。
- 全量测试通过（server 67.9s），`go vet` 干净。
- 阶段 2 剩余：继续领域拆分（media/emby/mdc/notify/userdata），把队列包进各领域服务对象。


## 19. 阶段 2 第十二批：抽出 `internal/media`（字幕转换 + ffprobe 封装）

- 新包 `internal/media`：
  - `subtitle.go`：`SubtitleToVTT`（.srt/.ass/.ssa/.vtt）、`DecodeSubtitleText`（BOM + GB18030 回退）、`SrtToVTT`、`AssToVTT` 及时间戳/ASS 标签正则。
  - `probe.go`：`ProbeInfo`、`FFprobeBin`/`FFmpegBin`（`MMA_FFPROBE`/`MMA_FFMPEG`）、`ProbeFile`、`ProbeInput`（ffprobe JSON 解析，4s 默认超时）。
- `server`：`subtitle.go` 只剩 `subtitleToVTT` 一行转发；`media_probe.go` 的 `mediaProbeInfo` 改为 `= media.ProbeInfo` 别名，`probeMediaFile`/`probeMediaInput` 转发；`transcode.go` 的 `ffprobeBin`/`ffmpegBin` 转发；顺手删掉未被任何地方调用的 `listSubFiles`/`subFile`/`subVideoExt` 死代码。
- 测试：`internal/media/media_test.go`（SRT/ASS 转 VTT、GBK 解码、缺失文件 ffprobe 返回 Error）。
- 全量测试通过（server 61.4s），`go vet` 干净。


## 20. 阶段 2 第十三批：抽出 `internal/emby`（不透明 ID 编解码 + 令牌提取）

- 新包 `internal/emby`：
  - `ids.go`：`CookieName`（`mma_emby_token`）、`PlaylistPrefixRe/HexIDRe/DigitIDRe`、`LibID`、`SeriesID/ParseSeriesID`、`SeasonID/ParseSeasonID`、`ParseEpisodeID`、`PersonID/PersonName/PersonJunk`、`SubtitleIndex`、`TokenFromRequest`（header / Authorization token= / query / cookie 顺序不变）。
- `server`：新增 `emby_alias.go` 转发，`emby_compat.go`/`emby_extra.go`/`emby.go` 删掉对应常量、正则与函数，调用点与测试零改动。
- 测试：`internal/emby/ids_test.go`（系列/季/集/演员 ID 往返与非法输入、SubtitleIndex、令牌四种来源提取）。
- 全量测试通过（server 60.2s），`go vet` 干净。


## 21. 阶段 2 第十四批：抽出 `internal/mdc`（库资格、任务索引、状态装饰）

- 新包 `internal/mdc`：
  - `EligibleLibrary(name, rootPath)`（JAV / 洋马 / 黄果三族判定）
  - `ItemInfo{ID,Status,Stage,Number,ErrMsg}`、`ItemIndex{Rel,Num}`、`EmptyItemIndex()`
  - `RelFromTarget`（从 target_path 推 catalog rel_dir）
  - `BuildItemIndex(db)`（读 mdc_ng.db task 表，同键取最大 id）
  - `ApplyState(out, eligible, info, linked)`（写 mdc_* 字段）
- `server`：`mdcItemInfo`/`mdcItemIndex` 变类型别名；`mdcEligibleLibrary`/`emptyMdcItemIndex`/`gapRelFromTarget`/`applyMdcState` 转发；`buildMdcItemIndex` 只做 enabled/db 检查后调 `mdc.BuildItemIndex`；字段引用 `idx.Rel/idx.Num` 更新；`catalog_test.go` 用导出字段构造。
- 测试：`internal/mdc/mdc_test.go`（资格判定、rel 推导、索引最大 id 胜出、ApplyState 三态）。
- 全量测试通过（server 63.3s），`go vet` 干净。


## 22. 阶段 2 第十五批：抽出 `internal/notify`（SSE Hub + Telegram 发送）

- 新包 `internal/notify`：
  - `hub.go`：`Hub`（`NewHub`/`Subscribe`/`Unsubscribe`/`Broadcast`，慢客户端丢消息、nil Hub 安全）。
  - `telegram.go`：`HTTPClient(proxy)`（25s 超时、可选代理）、`Sanitize(s, token)`、`SendText`、`SendPhoto`（<1KB 或失败回退文本，token 脱敏）。
- `server`：`eventHub` 改为 `notify.Hub` 类型别名，`events.go` 只保留 `handleEvents` SSE 处理器；`notify.go` 的 `notifyHTTPClient`/`notifySanitize`/`sendTGText`/`sendTGPhoto` 变一行转发；`webhook.go` 与 `catalog_test.go` 改调导出方法 `Broadcast`/`Subscribe`/`Unsubscribe`。
- 测试：`internal/notify/hub_test.go`、`telegram_test.go`（Broadcast 消息格式与 nil 安全；SendText 路径/表单、Telegram 错误透传与脱敏）。
- 全量测试通过（server 48.0s），`go vet` 干净。


## 23. 阶段 2 第十六批：抽出 `internal/userdata`（用户数据 schema、旧库迁移、级联删除）

- 新包 `internal/userdata`：
  - `schema.go`：`Schema`（play_progress/play_history/item_user/media_user + 索引）、`Tables`、`MigrateLegacy(db, legacyPath)`（legacy 表非空即跳过；attach ro 拷贝共有列；日志原样）、`DeleteForFiles(db, ids)`（400 分块删三表）。
  - `userdata_test.go`：迁移、重复运行幂等、按 file id 删除、nil db 安全。
- `server/userdata.go`：`userDataSchema` 保留为 `userdata.Schema` 别名（rbac.go 与测试零改动）；`migrateLegacyUserData` 只做路径判定后调 `userdata.MigrateLegacy`；`deleteUserDataForFiles` 保留 `userWriteMu` 后调 `userdata.DeleteForFiles`。
- 全量测试通过（server 59.8s），`go vet` 干净。


## 24. 阶段 2 第十七批：`routes.go` 按领域拆文件

- `routes.go`（1471 行）纯移动拆为四个文件，无任何逻辑改动：
  - `routes.go`：`Handler`、响应辅助别名、`firstOr`/`parseLimit`/`readBody`/`parseJSONBody`、`handleGet`/`handlePost` 分发、`errBadMdc`/`taskCols`。
  - `routes_tasks.go`：`taskWhere`/`handleTasks`/`handleIDs`/`handleOverview`/`handleActresses`/`handleLogs`/`handleConfig`。
  - `routes_assets.go`：`serveAsset`/`serveViewer`/`serveAdmin`/`serveDist`/`embyPublicBase`/`handleAvatar`/`handleImg`/`imgExtAllow`/`serveFile`/`handleLocalStream`。
  - `routes_post.go`：`handleLibsPost`/`handleFeaturesPost`/`parseIDList`/`handleAction`/`handleEmbyAction`/`handleEmbyProgress`。
- 函数集合与拆分前逐一比对一致（`git show HEAD:... | grep '^func '` diff 为空）。
- 全量测试通过（server 76.4s），`go vet` 干净。


## 25. 阶段 2 第十八批：GET/POST 路由改分发表

- `handleGet`：两个 `switch u` 改为包级分发表
  - `getRoutesEarly`（42 组键 / 75 路径，含别名）与 `getRoutesMain`（29 组，`default` 404 保留在函数尾部）。
  - 前缀路由（`/assets/`、`/admin/assets/`、`/api/admin/`）、`mdcOnlyRoutes` 门禁与 `default: 404` 位置语义不变；每个 case 体原样包进 `func(*Server, http.ResponseWriter, *http.Request, url.Values)` 闭包。
- `handlePost`：改为 `postRoutes` 表（19 条，方法表达式 `(*Server).handleX`）；`/api/admin/` 前缀与 `/api/action` 的 mdc 409 门禁保留在查表前。
- 路由键与原 `case` 逐一比对一致（GET 75/75、POST 19/19，无增减）。
- 全量测试通过（server 51.1s），`go vet` 干净。


## 26. 阶段 2 第十九批：`emby_compat.go` 按职责拆文件

- `emby_compat.go`（2948 行，100 个顶层块）纯移动拆为六个文件：
  - `emby_compat.go`：常量、缓存项类型、路径规范化、CORS、`handleEmbyCompat` 分发、鉴权、users、views、库名映射。
  - `emby_dto.go`：分页/类型判定、系列分组、日期、imageTag、Series/Season/Movie/Episode DTO、用户数据合并。
  - `emby_items.go`：列表/查询/系列/季/集/详情/图片/集文件枚举。
  - `emby_playback.go`：DeviceProfile 解析、PlaybackInfo、MediaSources、stream/transcode。
  - `emby_hls.go`：HLS 分片计算、会话管理、播放列表与分片输出。
  - `emby_sessions.go`：Session 进度上报、TrackSession、Sessions/最新/续播/NextUp、用户条目动作、收藏。
- 函数集合与拆分前逐一比对一致（diff 为空）；各文件 import 按实际使用重算。
- 全量测试通过（server 78.4s），`go vet` 干净。


## 27. 阶段 2 第二十批：Emby 列表缓存收进 `embyListCache`

- 新增 `internal/server/emby_cache.go`：`embyListCache`（零值可用）持有原 `Server` 上的 `embyCacheMu`/`embyCache`/`libTypes`/`libTypesAt`/`embyInflight`，方法 `Get`/`Put`（60s TTL，超 20 条清空）/`WaitInflight`/`StartInflight`/`EndInflight`/`CachedLibTypes`/`SetLibTypes`（5 分钟）；`embyListCacheEntry` 一并移入。
- `Server` 五个字段 → 一个值字段 `embyCache embyListCache`；`embyQueryRowsN` 单飞去重逻辑改用方法（`defer EndInflight` 时机不变）；`embyLibCollectionType` 用 `CachedLibTypes`/`SetLibTypes`。
- 新增 `emby_cache_test.go`：Put/Get/容量清空、单飞通道关闭与清理、libTypes 新鲜/过期。
- 全量测试通过（server 93.3s），`go vet` 干净。


## 28. 阶段 2 第二十一批：首页缓存收进 `homeCache`

- 新增 `internal/server/home_cache.go`：`homeCache`（零值可用）持有原 `Server` 上的 `homeLatestMu/homeLatestV`、`homeLibMu/homeLib`、`homeMdcMu/homeMdcV`，方法 `Latest`/`SetLatest`/`Lib`/`SetLib`/`Mdc`/`SetMdc`/`Clear`（`Clear` 只清 latest 与 lib，保留 mdc 缓存，与原 `homeCachesClear` 一致）。
- `Server` 六个字段 → 一个值字段 `homeC`；`emby.go` 的 `homeLib`/`homeLatest`/`homeMdcLatest`、`catalog_media.go` 的 `homeCachesClear`、`routes_post.go` 的库更新后清缓存全部改用方法；`New()` 不再预建 `homeLib` map（`SetLib` 懒初始化）。
- 新增 `home_cache_test.go`：零值读取、存取、Clear 语义（清 latest/lib 保留 mdc）、Clear 后写入。
- 全量测试通过（server 73.7s），`go vet` 干净。


## 29. 阶段 2 第二十二批：Emby 客户端会话收进 `embySessionStore`

- 新增 `internal/server/emby_session_store.go`：`embySessionStore`（零值可用）持有原 `embySessMu`/`embySess`，`WithLock(fn)` 在锁内懒初始化 map 并执行回调，`Len()` 返回会话数。
- `Server` 两字段 → 一个值字段 `embySess embySessionStore`；`embyTrackSession` 与 `embySessionsList` 的整段加锁临界区原样包进 `WithLock` 回调（锁范围、`return`/`delete` 语义不变）。
- 新增 `emby_session_store_test.go`：零值、写入计数、删除。
- 全量测试通过（server 64.4s），`go vet` 干净。


## 30. 阶段 2 第二十三批：Emby items 响应缓存收进 `itemsCache`

- 新增 `internal/server/items_cache.go`：`itemsCache`（零值可用）持有原 `itemsMu`/`items` 与 `itemsCacheEntry`；`Get`（120s TTL）、`Put`（超过 300 条按时间淘汰最旧 100 条，与原逻辑一致）。
- `Server` 两字段 → `itemsC itemsCache`，`New()` 不再预建 map；`embyItems` 的读取与写入/淘汰改调 `Get`/`Put`。
- 新增 `items_cache_test.go`：零值 miss、Put/Get、超限淘汰后不超过上限。
- 全量测试通过（server 62.0s），`go vet` 干净。


## 31. 阶段 2 第二十四批：TTL 小缓存收进结构体（`versionCache`/`scanCache`/`cdnCache`）

- 新增 `internal/server/ttl_caches.go`（均零值可用）：
  - `versionCache`：原 `verMu`/`verMap`/`verSeq`；`Get` 返回拷贝（300s TTL），`Put` 超 2000 条按 seq 淘汰最旧 500 条。
  - `scanCache`：原 `libScanMu`/`libScan`；`Get`/`Put`/`Clear`/`ForEach`（`folderStrmURLAllowed` 用 `ForEach` 在锁内遍历）。
  - `cdnCache`：原 `cdnMu`/`cdnLoc`；`Get`（90s TTL）/`Put`（超 64 条淘汰最旧 16 条）。
- `Server` 七字段 → `verC`/`scanC`/`cdnC`；`New()` 不再预建三个 map；`emby.go`/`folder.go`/`proxy.go`/`rbac.go` 调用点改方法；`proxy_test.go` 直接读缓存长度处改 `cdnC.m`。
- 新增 `ttl_caches_test.go`：版本缓存拷贝隔离与淘汰、扫描缓存遍历/清空、CDN 缓存上限。
- 全量测试通过（server 57.4s），`go vet` 干净。


## 32. 阶段 2 第二十五批：`emby.go` 按职责拆文件

- `emby.go`（1329 行，37 个顶层块）纯移动拆为四个文件：
  - `emby.go`：共享类型（`Version`/home 缓存类型/`verCacheEntry`/`embyOverviewCache`）、数字/时间辅助、Emby 身份与令牌（`embyToken`/`embyUp`/`embyServerID`/`embyUserID`/`embyUserToken`）、`itemRow`/`mediaHostFile`/`imagesLocal`/`itemVersions`。
  - `emby_media.go`：`embyDetail`/`isDigits`/`embyPlay`/`embyPlaylist`。
  - `emby_api.go`：`embyLibCounts`/`embyOverview`/`embyItems`/`mdcDirMap`/`invalidateMdcDirs`/`mdcTask`/`embyPosterBytes`/`embyImageBytes`/`truncateRunes`/`embyAction`/`pathExists`/`embyProgress`。
  - `emby_home.go`：`homeLibLatest`/`homeLatest`/`homeMdcLatest`。
- 函数集合与拆分前逐一比对一致（diff 为空）；各文件 import 按实际使用重算。
- 全量测试通过（server 53.9s），`go vet` 干净。


## 33. 阶段 2 第二十六批：剩余缓存收进结构体（overview / mdcDirs / mdcItem / strmIdx / folderStrm）

- 新增 `internal/server/server_caches.go`（均零值可用）：
  - `overviewCache`：原 `embyOVMu/embyOVV/embyOVAt/embyOVSet`；`Get(force)`（120s）、`Set`、`Invalidate`。
  - `mdcDirsCache`：原 `mdcDirs*`；`Get`（120s）/`Set`/`Invalidate`。
  - `mdcItemCache`：原 `mdcItemMu/V/At/Building`；`Get(ttl, build)` 保留 stale-while-revalidate 语义（首建同步、过期异步重建、构建中并发返回空索引），`Set`。
  - `strmIndexCache`：原 `strmIdxMu/strmIdx/strmIdxAt/strmBackfilling`；`Get(now)`（60s）/`Set`/`BeginBackfill`/`EndBackfill`/`Invalidate`。
  - `folderStrmCache`：原 `folderStrmMu/Set/At`；`Allowed(u, build)` 在锁内按 60s 重建集合（与原实现一致）。
- `Server` 字段改为 `embyOV`、`mdcDirs`、`mdcItemC`、`strmIdxC`、`folderStrmC`；`emby_api.go`/`mdc_item.go`/`routes_post.go`/`rbac.go` 调用点改方法。
- 新增 `server_caches_test.go`：overview 强制/失效、mdcDirs 失效、mdcItem 首建与过期异步重建、strm 索引与 backfill 标志、folderStrm 成员判定只构建一次。
- 全量测试通过（server 73.9s），`go vet` 干净。


## 34. 前端：横向海报自动识别（landscape 卡片）

- 新增 `web/viewer/src/posterorient.ts`：`initPosterOrient()` 在 document 捕获阶段监听所有 `img` 的 `load`（含懒加载与 innerHTML 重渲染），`naturalWidth/naturalHeight >= 1.15` 时给所在卡片（`.lcard`/`.rpost`/`.favcard`/`.watchedcard`）加 `landscape` 类；同时补扫已 `complete` 的图片（缓存命中）。
- `web/viewer/src/main.ts` 启动时调用 `initPosterOrient()`。
- `web/viewer/src/styles.css`：`.lgrid .lcard.landscape{grid-column:span 2}`，`.lcard/.lcard-home/.lcard-emby` 的 `.rimg` 切 `aspect-ratio:16/9`、`object-position:center 22%`（`.rpost.landscape` 原有规则复用）。
- `cd web && npm run build` 通过（tsc + vite，viewer/admin dist 已更新）。


## 35. 详情页：多剧照轮播 + 横向海报适配（V1.02.7）

- 后端 `catalogShotFiles`：剧集条目只取剧集根目录剧照（不再把每集 thumb 当剧照）；支持 `extrafanart/backdrops/stills/screenshots/extrathumbs/thumbs` 子目录；按内容 SHA1 去重（poster/fanart/thumb 同图只留一张）；最多 24 张。
- 后端 `handleCatalogShots`/`handleCatalogShot`：非剧集条目若本地剧照 < 4 张，追加 4 个视频抽帧剧照（`frame-1..4`），首次请求时用 ffmpeg 在 20/40/60/80% 位置抽帧缓存到 `<data_dir>/shots/<pub>_<k>.jpg`，并发上限 2。
- 前端 `detailmedia.ts`：`mountHero`（Emby 风格背景轮播 6s 淡入淡出 + 圆点）、`adaptPoster`（按真实宽高比 >=1.15 切横向海报布局）、`shotGalleryHtml`/`bindShotLightbox`。
- 电影详情页 `moviedetail`：`kb-art` 挂轮播；`kb-poster` 横向时 `.kb-body.has-landscape-poster` 切宽列 16/10；剧照标题带数量。
- 剧集详情页（home/season/episode）：保留并传递 shots；`se-hero` 挂轮播；`se-poster` 横向适配；剧集首页新增剧照画廊。
- 详情弹窗 `detail.ts`：海报横向适配 + 异步加载剧照画廊。
- 实测：DorcelClub 条目 shots=5（1 本地 + 4 抽帧），横向海报 1546x1030 自动加 `landscape`；国漫剧集 shots=1（根目录 fanart），hero 轮播 1 张、海报保持竖版。


## 36. 首页跳动与剧照横滑修复（V1.02.8）

- 首页跳动根因：SSE `item` 事件每 3 秒左右触发 `renderOverview()` 整页重建，DOM 先塌成 loading 占位再恢复，文档高度反复 11377→6237→10917；且无节流。
- 修复：`realtime.ts` 增加 15 秒刷新限流；`home.ts` 的 `__mmaRefreshHome` 改为调用 `window.__mmaReloadRails()` 原地刷新各轮播轨道（不重建整页、不出现占位塌陷），刷新后恢复 `scrollY`；`homerail.ts` 暴露 `__mmaReloadRails`；hero 容器初始即占位，无数据才隐藏。
- 剧照横滑：`shotGalleryHtml` 外包 `.kb-shots-wrap` + 左右箭头 `.kb-snav`；`bindHScroll` 支持箭头翻页、鼠标拖拽（区分点击放大）、竖向滚轮转横向、触摸原生滑动；滚动条改细可见（原先 `scrollbar-width:none` 无任何提示）。


## 37. 播放链路性能优化 P0/P1/P2（V1.02.9）

- P0 直连与热路径：
  - `libraryOfStrmURL` 由全表构建 `strmURLIndex`（204,621 行、0.57s）改为按 `media_file.strm_url` 索引单条 SQL（`idx_cat_file_strm_url`），并移除 `handleEmbyMedia` 对全表索引的依赖。
  - folder 库 `.strm` 新增 `/api/lib/stream`：浏览器 UA 可直接取 115 CDN（Chrome/130、VLC、curl 等签名 UA）时 302 到原始 strm302；其他浏览器 UA（115 CDN 会因签名 UA 不匹配返回 403）自动改走 `/api/emby/media` 服务端代理，前端仍保留 `proxy_src` 兜底。
  - `/api/stream` 同样按 UA 选择直连或代理；`/api/emby/media` 响应改为 `Cache-Control: private, max-age=300`，回看/拖动可复用已取 Range。
  - `backfillStrmURLs` 启动时后台执行，不再阻塞启动。
- P1 探测与转码：
  - `.strm` 播放信息补做编码探测（`mediaProbeStrmCachedTimeout`），`codec/acodec/container` 返回真实值（如 `hevc/aac`、`mp4`/`mkv`），避免先直读失败再转码。
  - Web 端转码新增 `/api/hls/master.m3u8` 与 `/api/hls/segment`（复用 `hlsSession`/`hlsServeSegment`，1s 首段 + 2s 后续 MPEG-TS 分片）；前端引入 `hls.js`，ArtPlayer/DPlayer/native 三种后端统一走 `attachHls`，拖动/续播用 `start` 参数从对应分片起播。
  - HLS 每次 ffmpeg 运行限制 `-t 120`，播完自动按需重启，避免暂停/关闭播放器后 4K 文件在后台整片转码。
- P2 启动/续播：
  - 直读播放续播位置改用媒体片段 `#t=<秒>`，首个 Range 请求直接落在续播点。
  - 视频代理使用独立 `mediaClient`（60s 响应头超时、独立连接池），与 strm302/控制面请求隔离。
  - 修复 ArtPlayer `type: undefined` 导致 `option.type require string` 报错（非 HLS 不再传 `type` 字段）。
- 实测：4K HEVC `一世独尊` 首段 `seg_0.ts` 0.73s（439KB），`seg_1.ts` 0.27s，ffprobe 为 h264 1920×1080 + aac；`牧神记` MKV 播放信息返回 `h264/aac/mkv`；`安多` HEVC+TrueHD 直读失败后自动切 HLS，hls.js 起播并成功拖动到 30s。

## 38. 阶段 2 收尾：大文件拆分（第二十七至三十八批，`refactor/v2`）

目标：把 `internal/server` 单包里的巨型文件按职责拆成 200–400 行的单元，全部为纯移动（函数集合 diff 为空），API 与行为零变化；每批独立 `gofmt` / `go build` / `go vet` / `TMPDIR=/tmp go test ./internal/server` 验证后提交。

- 缓存收口：`diskCache`（`server_caches.go`）收掉 Server 上最后的裸缓存字段 `diskMu/diskCache/diskAt/diskTTL`（commit `7118a32`）。
- 文件拆分：
  - `catalog_media.go`（1672 行）→ `catalog_media.go` / `catalog_media_home.go` / `catalog_media_shots.go` / `catalog_media_http.go`，再拆 `catalog_detail.go` / `catalog_play.go` / `catalog_action.go`
  - `rbac.go`（1901 行）→ `rbac.go` / `auth_handlers.go` / `library_access.go` / `admin_users.go` / `admin_rbac.go`，再拆 `rbac_store.go` / `rbac_users.go`
  - `catalog_scan.go` → `catalog_scan.go` / `catalog_scan_reconcile.go` / `catalog_scan_util.go`，再拆 `catalog_scan_index.go`
  - `catalog.go` → `catalog.go` / `catalog_sync.go` / `catalog_fts.go` / `catalog_rescan.go` / `catalog_query.go` / `catalog_handlers.go`
  - `gaps.go` → `gaps.go` / `gaps_handlers.go` / `gaps_batch.go`，再拆 `gaps_stats.go`
  - `webhook.go` → `webhook.go` / `webhook_handlers.go` / `webhook_mdc.go` / `webhook_inbound.go`，再拆 `webhook_deliver.go`
  - `emby_items.go` → `emby_items.go` / `emby_query.go` / `emby_series.go` / `emby_detail.go` / `emby_episodes.go` / `emby_image.go`
  - `emby_extra.go` → `emby_extra.go` / `emby_similar.go` / `emby_persons.go`
  - `routes.go` → `routes.go` / `routes_get.go` / `routes_postmap.go`，`routes_get.go` 再拆 `routes_get_main.go`
  - `store.go` → `store.go` / `store_query.go` / `store_progress.go` / `store_stats.go`
  - `features.go` → `features.go` / `features_meta.go` / `features_disks.go` / `features_sanitize.go`
  - `folder.go` → `folder.go` / `folder_items.go` / `folder_play.go` / `folder_stream.go`
  - `emby_sessions.go` → `emby_sessions.go` / `emby_resume.go` / `emby_actions.go`
  - `emby_compat.go` → `emby_compat.go` / `emby_auth.go` / `emby_views.go`
  - `emby_api.go` → `emby_api.go` / `emby_action.go`
- 结果：非测试 Go 代码仍约 2.0 万行，但最大单文件从 1901 行降到 467 行（`admin_users.go`）；全量 `go test ./...` 12 个包全绿。
- 阶段 2 仍未做（需要单独立项）：把 `internal/server` 整体拆成领域包（`Server` 结构体仍持有较多字段），前端阶段 4（Vue 3/严格类型）也未开始。

## 39. 阶段 2 收尾：薄层拆包（第 1 组，`refactor/v2`）

- `internal/store/util.go`：`server/util.go` 的纯工具函数全部迁入并导出（`PyQuote`/`JSONBytes`/`RealPath`/`IsWithin`/`DirExists`/`FileSize`/`ClampInt`/`ParseClampedInt`/`ParseISOTime`/`StripTags`/`CleanPlot`/`ErrString`/`ErrNotFound`/`ErrStr`/`FmtInt`/`CleanSlashPath`/`JoinSlash`/`SlashDir`/`SlashBase`/`Warnf`/`PyTruthy`/`PyStr`/`AsMap`/`AsSlice`），server 侧调用点统一改 `store.*`，`server/util.go` 删除。
- `internal/store/disk_unix.go`、`disk_windows.go`：`DiskUsage` 从 server 迁入。
- `state_migrate.go` 删除，`rbac_store.go` 直接调 `store.MigrateLegacyState`。
- 新增 `internal/nfo`：`server/nfo.go` 整体迁入并导出（`ParseNfoFile`/`NfoInfo`/`NfoFull`/`NfoClean`/`ParseNfoFolder`/`SameNfo`/`FindPoster`/`FindArt`/`VerLabel`/`HasVideoExt`）；server 用 `nfopkg` 别名导入，避免与局部变量 `nfo` 冲突。
- 新增 `internal/logging`：`setupLogging` + `slogWriter` 迁入为 `logging.Setup`/`writer`，`logging_test.go` 同步迁走；server 只留 `setupLogging()` 包装和 `writeErr`。
- `internal/config/store.go`：`configStore`（`Load`/`Save`/`Update`/`LoadLocked`）与 `atomicWriteFile` 迁入 `config.Store`，server 字段 `cfgStore *config.Store`，测试改用 `config.NewStore(path)`。
- 验证：`gofmt -l` 无输出，`go build ./...`、`go vet ./...` 通过，`TMPDIR=/tmp go test -count=1 ./...` 13 个包全绿（server 78s）。
- 仍未拆（依赖 `*Server` 运行时状态，需要先建 service 结构体）：`notify.go`/`events.go`、`userdata.go` 的 Server 方法、`config.go` 的 `Config` 装配与 `systemconfig.go`/`features*.go`、`gaps`/`folder`/`webhook`/`media` 补齐、`catalog` 补齐、`emby` 补齐、`auth`/admin 与路由装配。

## 40. 阶段 2 收尾：薄层拆包（第 2 组，`refactor/v2`）

- `internal/notify`：新增 `message.go`（`Enabled`/`EventEnabled`/`ItemCaption`/`ParseEmbyUserConf`）与 `sse.go`（`ServeSSE`）；server 的 `notify.go` 只保留 Server 编排（读配置、落库、发推送、emit），`events.go` 的 SSE 循环改为 `notify.ServeSSE`。
- `internal/userdata`：新增 `liballowed.go`（`LibAllowed`），server 的 `libAllowed` 删除，调用点改 `userdata.LibAllowed`。
- `internal/config/runtime.go`：`Config`/`PathMapEntry`/`DiskEntry`/`EnvOr`/`EnvIntOr`/`ParseKVPairs`/`ExeDir`/`DefaultConfig`/`LoadConfig`/`ConfigToServer` 迁入；server `config.go` 只剩类型别名 + 薄包装（`Library` 保留 server 侧 JSON tag，避免 API 字段名变化）；`scripts/release.sh` 的 `CONFIG` 改为 `internal/config/runtime.go`。
- `internal/config/sanitize.go`：`SanitizeSecrets`（原 `sanitize`）迁入。
- `internal/media`：server `probeMediaFile`/`probeMediaInput` 去重，直接复用 `media.ProbeFile`/`ProbeInput`；新增 `host.go` `IsPrivateHost`（原 `isPrivateMediaHost`）。
- `internal/httpapi/client.go`：`NewClient`（原 `newHTTPClient`）。
- 验证：`gofmt -l` 空，`go build`/`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 68.6s）。
- 仍未拆（依赖 `*Server` 状态，需 service 结构体）：`notify.go` 编排、`events.go` handler、`userdata.go` 的 `userDB`/`catItemRowsByIDs`、`systemconfig.go`/`features*.go`、`gaps`/`folder`/`webhook`/`catalog`/`emby`/`auth`/admin/路由。

## 41. 阶段 2 收尾：薄层拆包（第 3 组，`refactor/v2`）

- `internal/catalog/rows.go`：`LibRef`、`LibraryRefs(db, withItems)`、`ItemRowsByIDs(db, ids)`；server 的 `library_ref.go` 改为 `type catalogLibRef = catalog.LibRef` + 薄包装，`userdata.go` 的 `catItemRowsByIDs` 改调 `catalog.ItemRowsByIDs`。
- `internal/catalog/gaps.go`：查缺补漏的 SQL 条件常量（`GapJavCond`/`GapRelExpr`/`GapLinkedCond`/`GapFailedCond`）、`GapInt`/`GapStr`、`GapTaskInfo`/`GapMdcIndex`（字段导出）、`BuildGapIndex(db)`、`ItemFolderRel`、`ComputeGapStats(db, idx)`；server 的 `gaps.go`/`gaps_stats.go` 只保留缓存、快照刷新、批量任务编排和 HTTP handler。
- 验证：`gofmt -l` 空，`go build`/`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./internal/catalog ./internal/server` 绿（catalog 2.4s、server 101s）。
- 运行影响：无。所有改动只在本地 `refactor/v2` 分支，未 push、未发版；线上 9216 运行的是 `/vol1/hermes/tools/mma-go-standalone`（V1.02.9，PID 4120457，`/healthz` 返回 `{"ok":true}`），不读取该仓库。

## 42. 阶段 2 收尾：查缺补漏整域迁出（`internal/gaps`，`refactor/v2`）

- 新增 `internal/gaps`：`Deps{CatDB, CatalogItemMap, MdcEnabled, MdcDB, MdcTaskIDForItem, MdcCall, FileExists}` + `Service`（快照缓存、items 缓存、批量任务队列全部收进结构体，不再挂 `Server`）。
- `gaps.go`：`NewService`/`CacheClear`/`TriggerRefresh`/`GetSnapshot`/`IsRefreshing`/`BuildMdcIndex`/`ComputeStats`/`SyncMdcTablesFor`/`Items`/`Stats`/`StatInt`。
- `batch.go`：`BatchItem`/`BatchJob`（导出字段）、`StartBatch`/`RunBatch`/`BatchSnapshot`/`BatchList`/`SeedBatchJob`/`BatchJobCount`。
- `gaps_test.go`：服务实例隔离与 `StatInt` 单测。
- server 侧：`store.go` 字段 `gap gapStore` → `gaps *gaps.Service`，`New` 里用闭包装配 `Deps`；`server/gaps.go` 只剩 `gapRelFromTarget` + 4 个薄包装；`gaps_stats.go` 删除；`gaps_batch.go` 只留 `mdcCall`/`mdcTaskIDForItem`/两个 HTTP handler（改调 `s.gaps.BatchSnapshot/BatchList`）；`userdata_test.go` 改用 `SeedBatchJob`/`BatchJobCount`。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 14 个有测试的包全绿（server 50.7s、gaps 0.015s）。
- 运行影响：无（仅本地分支，线上 9216 二进制未动）。

## 43. 阶段 2 收尾：webhook 纯逻辑 + 系统设置应用迁出（`refactor/v2`）

- 新增 `internal/webhook`：`Event`/`Endpoint`/`Result`、`RetryDelays`、`NewClient`、`LevelRank`、`ParseYAMLList`、`ParseEndpoints`、`EndpointMatches`、`AnyMatch`、`NewEventID`；`webhook_test.go` 覆盖匹配规则与解析默认值。server 的 `webhook.go` 用类型别名 + 薄包装保持调用点/测试不变，`webhookConfig`/`emit`/投递/去重仍在 server（依赖 `cfgStore`/`emit`/authStore）。
- `internal/config`：`ApplySystemMap(c *Config, m map[string]any)`；server 的 `applySystemMap` 改一行委托。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 15 个有测试的包全绿。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 44. 阶段 2 收尾：webhook 投递引擎迁出（`internal/webhook/deliver.go`，`refactor/v2`）

- `internal/webhook` 新增 `Service`：`Deps{Config, AllowPrivate, Client, Record}`；持有投递队列（512）、并发信号量（8）、停止通道、60s 去重表；方法 `Deliver`/`Post`/`Close`，内部 `loop`/`deliverWithRetry`/`record`；HMAC 签名、私有地址校验、重试退避全部迁入。
- server：`store.go` 删除 `webhookOnce/webhookQ/whSem/whStop/whDedupe`，新增 `wh *webhook.Service` 并在 `New` 里装配 `Deps`；`webhook_deliver.go` 只留 `emit`（环形缓存 + SSE + 调 `s.wh.Deliver`）、`webhookSilenceSec`/`webhookRingSuppressed`、`webhookRecord`（落 `webhook_delivery` 表）与 `webhookPost` 薄包装；`Close()` 改调 `s.wh.Close()`。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 15 个有测试的包全绿（server 87.2s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 45. 阶段 2 收尾：webhook 日志查询/重试迁出（`internal/webhook/log.go`，`refactor/v2`）

- `internal/webhook` 新增 `LogFilter{Level,Category,Action,Ok,Q,Since,Until}` + `Where()`、`LikeEscape`、`LogList(db, f, limit, offset)`、`LogExport(db, f, max)`、`MergeSecrets(incoming, old)`、`Service.RetryOne(db, id)`（按原 URL 找端点、重建事件、`Post` + `record`）。
- `internal/catalog` 新增 `QueryMapsErr(db, q, args...)`（保留错误的版本，供 CSV 导出使用）。
- server `webhook_handlers.go`：`handleWebhookLog` 改调 `LogList`/`LogExport`，`webhookRetryOne` 改调 `s.wh.RetryOne`，`mergeWebhookSecrets` 改调 `webhook.MergeSecrets`；`webhook_log` 单测覆盖 `Where()` 参数顺序与 `MergeSecrets`。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 15 个有测试的包全绿（server 70.2s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 46. 阶段 2 收尾：folder 域迁出（`internal/folder`，`refactor/v2`）

- 新增 `internal/folder`：`Service` + `Deps{Libraries, ResolveHostPath, Progress, EmbyMediaHost}`；`ScanCache`/`ScanEntry`/`Item` 移入包内（原 `server/ttl_caches.go` 的 scanCache 段删除）。
- 方法：`ScanLibrary`、`LibByName`、`ClearScan`、`LibraryItems`、`LibLookup`、`ItemVersions`、`Play`、`Detail`、`NfoList`、`FileBytes`、`PosterBytes`、`SrcForHostfile`、`DirectSrcForHostfile`、`ReadStrm`、`AllowedMediaFile`；`folder_test.go` 覆盖扫描/查找/版本/白名单。
- `config.Library` 补 `json` tag，`server.Library` 改为 `= config.Library` 别名（JSON 输出键不变）。
- server `folder.go`/`folder_items.go`/`folder_play.go`/`folder_stream.go` 变薄包装（`folderService()` 懒初始化，兼容零值 Server 测试）；`handleLibStream` 与 `nowUnix` 留在 server。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 16 个有测试的包全绿（server 92.6s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 47. 阶段 2 收尾：libcfg 域迁出（`internal/libcfg`，`refactor/v2`）

- 新增 `internal/libcfg`：`Service` + `NewService(cfg func() config.Config, store *config.Store)`，迁入 `HostPath/HostPathRoot/EmbyHost/ResolveHostPath/DefaultLibraries/NormalizeLibPath/CleanLib/GetLibraries/SaveLibraries/LibsState/EmbyPageLibraries/EmbyLibsWhere/LibOfPath/EmbyLibName/FsRoots/DisplayToHost/FsBrowse`；`libcfg_test.go` 覆盖路径映射/穿越拒绝/库清洗与保存。
- server `features.go` 变薄包装（`libService()` 懒初始化，`s.cfg` 以闭包传给包内，`cfgStore` 直接注入）；`server/store.go` 新增 `libcfg *libcfg.Service` 字段。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 17 个有测试的包全绿（server 57.2s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 48. 阶段 2 收尾：system 配置读写迁入 `internal/config`（`refactor/v2`）

- 新增 `internal/config/system.go`：`SystemKeys`、`SysSnapshot(st)`、`(Config).SystemPayload(st, watch, webhookEndpoints)`、`SystemUpdateResult{Keys,WatchChanged,WatchVal}`、`UpdateSystem(st, req, endpointsJSON, endpointsSet)`（空 `tg_token`/`webhook_inbound_token` 忽略、`webhook_inbound_token_clear` 删除、`catalog_watch` 归一 1/0）。
- server `systemconfig.go`：`sysCfgSnapshot`/`systemConfigPayload` 变薄包装，POST 分支改调 `config.UpdateSystem`；Webhook URL 校验与 secret 合并仍在 server（依赖 `internal/webhook`）。
- `internal/config/system_test.go` 覆盖 watch 归一、token 空值忽略与清除、endpoints 写入、payload 字段。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 17 个有测试的包全绿（server 78.3s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 49. 阶段 2 收尾：RBAC 数据层迁出（`internal/rbac`，`refactor/v2`）

- 新增 `internal/rbac`：`Schema`、角色/权限常量（`RoleOwner/RoleAdmin/RoleUser`、`Perm*`、`AllPermissions`、`PermissionDescriptions`、`RolePermissions`、`BcryptCost`、`SessionTTL`）、`User`（`Can`/`PermissionList`）、`NewID`、`Seed`、`EnsureOwner`、`ScanUser`、`UserByID`、`UserByUsername`、`ResolveRoleID`、`RoleExists`、`ListUserIDs`、`CreateUser`、`UpdateUser`、`SetPasswordHash`、`SetPassword`、`RevokeSessions`、`DeleteUser`、`UserLibraries`、`SetLibraries`；`rbac_test.go` 覆盖建 owner→建/改用户→授权→重置密码→删除全链路。
- server：`rbac.go` 常量/`AuthUser`/`rbacSchema` 改别名并保留 `authStore` 与 context 助手；`rbac_store.go` 的 `seedRBACLocked`/`ensureOwnerLocked` 改调 `rbac.Seed`/`rbac.EnsureOwner`；`rbac_users.go` 保留会话/审计/`authEnabled`，用户查询改调 `rbac`；`admin_users.go` 的用户 CRUD、角色校验、库授权改用 `rbac` 函数（HTTP 层仍在 server）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 18 个有测试的包全绿（server 57.1s，rbac 0.52s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 50. 阶段 2 收尾：admin HTTP 层迁出（`internal/admin`，`refactor/v2`）

- 新增 `internal/admin`：`Handler` + `Deps{StateDB, CurrentUser, Audit, CatalogLibraryName, CatalogLibraryRefs, CatalogLibraryPublicIDByName}`，自带 JSON/body 小工具与 `firstAny`/`intVal`/`parseLimit`；`ServeAdmin` 路由 `/api/admin/{users,users/:id,users/:id/reset-pw,users/:id/libraries,roles,roles/:id/permissions,libraries,audit}`，用户 CRUD、角色权限、库授权、审计查询全部搬入（`admin_test.go` 走 httptest 全流程）。
- server：`admin_users.go` 只剩 `adminHandler()`（懒初始化 + 闭包装配 `Deps`）与 `handleAdmin`；`admin_rbac.go` 保留 `firstAny`/`intVal`/`addStateColumn`（其他 handler 仍用）；`store.go` 新增 `admin *admin.Handler`。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 19 个有测试的包全绿（server 49.7s，admin 1.37s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 51. 阶段 2 收尾：emby 纯逻辑迁出（`internal/emby/profile.go` + `hls.go`，`refactor/v2`）

- 新增 `internal/emby/profile.go`：`DeviceProfile`、`ParseDeviceProfile(body)`、`ProfileListHas`、`ProfileDirectPlay`；server `parseEmbyDeviceProfile` 只做方法/大小检查后转发。
- 新增 `internal/emby/hls.go`：`HLSSegmentSeconds`/`HLSFirstSegmentSeconds`、`HLSSegStart`/`HLSSegIndex`/`HLSSegCount`/`HLSSegDuration`；server `hlsSeg*` 变一行包装。
- `profile_test.go` 覆盖 profile 解析、h265→hevc 直连判定、HLS 分段边界。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 19 个有测试的包全绿（server 55.0s，emby 0.021s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 52. 阶段 2 收尾：HLS 会话管理迁出（`internal/hls`，`refactor/v2`）

- 新增 `internal/hls`：`Manager` + `Deps{FFmpegBin, AcquireSlot, Strm302, CDNUserAgent}`；`Session{Dir, StartIdx, LastIdx, Done}`；`SessionIdle`/`SessionMaxSeconds`；`SegmentReady(dir, idx)`、`GetSession(hp, input, isURL, idx)`，内部含重启判定、ffmpeg 参数拼装、空闲清理、reap 与目录延迟删除。
- server：`store.go` 的 `hlsMu`/`hlsSessions` 换成 `hls *hls.Manager`；`emby_hls.go` 删除 `hlsSession`/清理/启动实现，保留 `hlsMgr()` 懒初始化、`hlsGetSession`/`hlsSegmentReady` 薄包装与 `hlsPrestart`/`hlsServeSegment` handler（`sess.Dir`/`sess.Done`）。
- `hls_test.go` 覆盖 `SegmentReady` 与空 manager 初始化。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 20 个有测试的包全绿（server 63.1s，hls 0.006s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 53. 阶段 2：目录监听迁出（`internal/watch`）

- 新增 `internal/watch`：`Service` + `Deps{Libraries, ResolveHostPath, ScanDir, IsExtraDir, IsSubtitle}`；`New(d, enabled)`、`Enabled`/`Running`/`SetEnabled`/`Start`/`Stop`/`Refresh`/`Status`/`Targets`/`LibForPath`/`ProcessPaths`，内部保留 fsnotify 监听循环、深度注册、事件合并、失败记录与延迟清扫。
- server：`Catalog` 的 `watchMu/watchEnabled/watcher/watchStarted/watchEvents/watchLastAt/watchLastErr/watchRoots/watchFailed/watchFailMu/watchAddMu` 10 个字段合并为 `watch *watch.Service`；`ensureCatalog` 装配 Deps（`ScanDir` 回调 `c.scanFolder(lib, dir, true)`）；`catalog_watch.go` 只留薄包装；`export.go` 停监听改 `s.cat.watch.Stop()`；`catalog_scan_index.go` 改 `c.watch.Running()`；`catalog_test.go` 的 `processWatchPaths` 调用改为单参数。
- `watch_test.go` 覆盖 Targets 合并/忽略规则与 ProcessPaths 回调。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 21 个有测试的包全绿（server 49.9s，watch 0.030s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 54. 阶段 2：库访问控制迁出（`internal/access`）

- 新增 `internal/access`：`Service` + `Deps{Granted, LibraryRefs, Libraries}`、`Ref{PublicID, Name, Enabled}`；`AllowedForUser`/`CanView`/`CanPlay`/`AccessibleNames`/`FilteredLibraries`，以及纯函数 `AppendLibFilter`（nil=全部、空 map=1=0、否则 `col in (?,...)` 排序参数）。
- server：`library_access.go` 的 `accessSvc()` 懒装配（`Granted` 查 `library_access` 表，`LibraryRefs` 映射 `catalogLibraryRefs(false)`）；`allowedLibrariesForUser`/`canViewLibrary`/`canPlayLibrary`/`accessibleLibraryNames`/`filteredLibraries` 变一行委托；`catalog_alias.go` 的 `appendAllowedLibFilter` 委托 `access.AppendLibFilter`。请求级辅助（`allowedLibraries(r)`、`itemAccessAllowed`、`denyItemAccess`、`denyLibraryAccess`）仍留在 server。
- `access_test.go` 覆盖管理员/普通用户/无授权库/空授权/过滤拼接。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 22 个有测试的包全绿（server 59.4s，access 0.018s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 55. 阶段 2：首页/历史/收藏查询迁出（`internal/home`）

- `internal/catalog` 新增 `NumOf`/`CatFirst`（`numRe` 一并移入），server `catalog_media.go` 的 `numOf`/`catFirst` 改为委托。
- 新增 `internal/home`：`Service` + `Deps{UserQueryMaps, CatQueryMaps, CatCount, ItemRowsByIDs, ItemMap, CatalogUsable}`；方法 `PlayHistory`/`Favorites`/`Latest`/`Continue`/`Hero`/`LibLatest`，内部用 `access.AppendLibFilter` 与 `userdata.LibAllowed`。
- server：`catalog_media_home.go` 只剩 `homeSvc()` 装配与 6 个一行委托；`homeCachesClear` 留 server。
- `home_test.go`：LibLatest 权限/去重、Latest 今日→本周回退与不可用分支。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 23 个有测试的包全绿（server 71.1s，home 0.011s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 56. 阶段 2：Emby DTO 纯逻辑迁出（`internal/emby/dto.go`）

- 新增 `internal/emby/dto.go`：`SeriesKeyOf`/`SeriesNameOf`/`SeasonNo`/`SeasonName`/`SeriesGroup{Key,Rows}`/`GroupSeries`/`Date`/`DateCreated`/`Page`/`TypesUnsupported`/`SortEpisodes`（依赖 `catalog.MapStr/MapInt64Must/SeriesKeyForItem/SeriesTitle`）。
- server：`emby_dto.go` 的 `embySeriesGroup` 改为 `emby.SeriesGroup` 别名，`embyDate`/`embyDateCreated`/`embyPage`/`embyTypesUnsupported` 变一行委托；`emby_series.go` 的 `embySortEpisodes` 委托；6 处 `embySeriesGroup{rows:` 与 `g.rows`/`grp.rows` 改为导出字段 `Rows`。
- `emby/dto_test.go` 覆盖日期/分页/类型过滤/排序/分组；Date 断言按本地时区（CST）比较。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 23 个有测试的包全绿（server 50.8s，emby 0.005s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 57. 阶段 2：Emby 媒体源构建迁出（`internal/playback`）

- 新增 `internal/playback`：`File{Item, File}`、`Deps{Probe, ProbeStrm, SubtitleStreams}`、`Service.SourcesForFilesProfile(embyID, files, prof, startTicks, tok)`；包含直连/HLS 分流、MediaStreams 组装、TranscodingUrl 拼接（相对路径不带 `/emby` 前缀）。
- server：`emby_playback.go` 的 `embyMediaSourcesForFilesProfile` 改为装配 `playbackSvc()` + 转换 `[]embyEpisodeFile → []playback.File`；`embyMediaSources*` 与 `embyResolveStreamFile`/`embyStream`/`embyTranscode` 仍留 server（HTTP 层）。
- `playback_test.go`：nil profile 直连、hevc/mkv 对 h264 限定 profile 走 HLS、TranscodingUrl 参数与 token 编码、流数量。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 24 个有测试的包全绿（server 51.1s，playback 0.008s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 58. 阶段 2：静态资源/文件服务纯逻辑迁出（`internal/assets`）

- 新增 `internal/assets`：`AssetContentType`（内嵌 web 资源扩展名）、`DistContentType`（前端构建产物）、`FileContentType(hp, fallback)`、`ParseRange(header, size) (start, end, code)`（200/206/416，单范围、后缀范围 `-N`、非法回退、越界 416）。
- server：`routes_assets.go` 的 `serveAsset`/`serveDist` 改调内容类型函数；`serveFile` 与 `handleLocalStream` 的 `mime.TypeByExtension` 改调 `FileContentType`；`handleLocalStream` 手写 Range 解析整段替换为 `ParseRange` + 416 分支。
- `assets_test.go`：11 组 Range 用例（空、非法、后缀、越界、倒序、多段取首段）与内容类型断言。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 25 个有测试的包全绿（server 117.6s，assets 0.007s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 59. 阶段 2：版本/集标签纯逻辑迁出（`internal/catalog/versions.go`）

- 新增 `internal/catalog/versions.go`：`VideoStem`、`ItemFolderSeason`、`FileLabel`、`IsShowItem`、`SortEpisodeFiles`、`VersionNum`、`VersionTag`、`VersionUserState`、`PreferPosterPath`（`ItemFolderRel` 已存在于 `catalog/gaps.go`，复用）。
- server：`catalog_media.go` 删除对应函数体，保留同名一行委托；删掉未使用的 `catEpisodeCnLoose` 与 `regexp` 依赖。
- `catalog/versions_test.go` 覆盖版本标签/编号、集标签、排序与普通文件判定、用户状态百分比、海报路径修复。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 25 个有测试的包全绿（server 53.7s，catalog 1.2s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 60. 阶段 2：CDN 直链解析迁出（`internal/proxy`）

- 新增 `internal/proxy`：`DirectUAOK(ua)`、`Cache` 接口、`Deps{Fetch, Cache, UserAgent}`、`Service.LocationCtx`/`LocationCachedCtx`（pickcode 作 key、force 刷新、302/301/303/307/308 取 Location、纯 HTTP 不跟随跳转）。
- server：`proxy.go` 的 `directUAOK` 委托；`proxySvc()` 把 `s.fetchCtx`（rawClient）与 `&s.cdnC` 注入；`strm302Location*` 四个方法变一行委托；`cdnOpen`/`mediaTargetAllowed`/`handleEmbyMedia` 仍留 server。
- `proxy_test.go`：UA 白名单、pickcode 缓存命中/强制刷新、UA 头传递、非法 URL。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 26 个有测试的包全绿（server 49.3s，proxy 0.004s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 61. 阶段 2：Emby 凭据/探活缓存迁出（`internal/emby/creds.go`）

- 新增 `internal/emby/creds.go`：`CredsDeps{OpenRO, PsDB, AuthDB, NoEmby, APIJSON}`、`Creds`；方法 `Token`（ps.db settings，600s）、`Up`（/System/Info 2s，30s）、`ServerID`（成功即永缓存）、`UserID`（/Users，成功即永缓存）、`UserToken`（authentication.db Tokens_2，60s，空则回落 Token）；各用独立 mutex，避免 `UserToken→Token` 递归死锁。
- server：`emby.go` 删除 5 个方法体，改为 `embyCreds()` 懒装配（`s.openRO`、`cfg.PsDB/EmbyAuthDB/NoEmby`、`embyJSON` 适配）；`store.go` 删除 5 组 token/up/sid/uid/utok 字段与 mutex，换成 `embyCredsCache *emby.Creds`。
- `emby/creds_test.go`：临时 sqlite 验证 Token/UserToken/回落；NoEmby 不触发 API；Up/ServerID/UserID 缓存命中（3 次调用）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 26 个有测试的包全绿（server 72.1s，emby 0.239s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 62. 阶段 2：Emby 客户端会话存储迁出（`internal/sessions`）

- 新增 `internal/sessions`：`ClientSession`、`Store`（`WithLock`/`Len`）、`List(active, userID, isAdmin, serverID, now)`（空闲过期清理、非管理员只看自己、NowPlayingItem/PlayState DTO 组装，时间用 `emby.Date`）。
- server：`emby_session_store.go` 变类型别名（`embyClientSession`/`embySessionStore`）；`emby_sessions.go` 删除结构体定义与列表实现，`embySessionsList` 改为取参数后一行调 `s.embySess.List(...)`；`embyTrackSession` 不动（仍用请求头/catalog 元数据写 Store）。
- `sessions_test.go`：非管理员过滤+过期清理+DTO 字段、管理员可见、ActiveWithinSeconds 窗口。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 27 个有测试的包全绿（server 141.9s，sessions 0.006s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 63. 阶段 2：扫描文件辅助迁出（`internal/scanner`）

- 新增 `internal/scanner/scanutil.go`：`IsExtraDir`、`IsSubtitleFile`、`SubLangOf`、`SubLabelOf`、`SubFile`、`ListSubs`、`FindNfoFile`、`ParsePremiereValue`、`DirHasVideo`（纯文件系统逻辑，依赖 `nfo.HasVideoExt`）。
- server：`catalog_scan_util.go` 只剩 `catalogSubFile = scanner.SubFile` 别名与 8 个一行委托；`catalog_scan.go`/`catalog_scan_index.go`/`catalog.go` 调用点不动。
- `scanner/scanutil_test.go`：额外目录/字幕扩展名/语言/标签、ListSubs 归属过滤、FindNfoFile、Premiere 日期解析、DirHasVideo。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 28 个有测试的包全绿（server 51.2s，scanner 0.017s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 64. 阶段 2：请求体解析与媒体库校验迁出（`internal/httpapi`、`internal/libcfg`）

- `internal/httpapi/httpapi.go` 新增 `ReadBody`、`ParseJSONBody`、`ParseLimit`、`ParseIDList`（≤200 个 id，非数字元素直接失败，语义与原实现一致）。
- `internal/libcfg` 新增 `Service.ParseLibraries(raw any) ([]config.Library, string)`：cleanLib、重名校验、非 emby 库目录存在性校验与原有错误文案（含 emby 提示）。
- server：`routes.go` 的 `readBody`/`parseJSONBody`/`parseLimit` 改一行委托；`routes_post.go` 的 `parseIDList` 改委托，`handleLibsPost` 校验循环替换为一次 `ParseLibraries` 调用。
- 测试：`httpapi_test.go` 新增请求辅助用例；`libcfg_test.go` 新增 `TestParseLibraries`（类型错/成功/重名/路径不存在/空名）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 28 个有测试的包全绿。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 65. 阶段 2：扫描目录遍历器迁出（`scanner.WalkVideoDirs`）

- `internal/scanner/scanutil.go` 新增 `WalkVideoDirs(root, maxDepth, stopped, onDir) (seen map[string]bool, aborted bool)`：跳过隐藏/额外目录、按深度剪枝、只上报直接含视频的目录、`rel` 用 `/` 且根为 `.`、`stopped()` 触发 `SkipAll` 并返回 `aborted`。
- server `catalog_scan.go`：`scanLibrary` 的 `filepath.Walk`（深度 4）与 `scanFolder` 的 `filepath.Walk`（深度 3）都改为调用 `WalkVideoDirs`；状态计数、`scanDirUnchanged`、`indexFolder`、`reconcileMissing*`、空库保护逻辑不变。
- `scanner_test`：`TestWalkVideoDirs`（隐藏/Trailers 跳过、嵌套季目录、深度 0、stopped 中止）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 28 个有测试的包全绿（server 54.4s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 66. 阶段 2：目录元数据读取迁出（`scanner.ReadFolderMeta`、`nfo.Strings/JSONStringArray`）

- `internal/nfo/nfo.go` 新增 `Strings(m, key) []string` 与 `JSONStringArray(v any) string`；server `catalog_handlers.go` 的 `nfoStrings`/`jsonStringArray` 改一行委托。
- `internal/scanner/folder_meta.go` 新增 `FolderMeta` 与 `ReadFolderMeta(folder, root, relDir)`：目录列表与视频排序、季目录回退父目录取 NFO/海报、标题/num/简介/年份/首播、nfo/dir/视频 mtime、tags/genres/actors JSON、itemSeason、seriesKey；无视频返回空 Videos。
- server `catalog_scan_index.go` 的 `indexFolder` 头部约 90 行替换为一次 `scanner.ReadFolderMeta` 调用 + 局部变量绑定，DB 事务/文件合并/artwork/FTS/SSE 通知逻辑不动。
- 测试：`scanner/folder_meta_test.go`（季目录父 NFO 回退、artwork、tags JSON、空目录、缺目录报错）；`nfo/nfo_test.go`。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 48.8s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 67. 阶段 2：单文件元数据迁出（`scanner.MediaFileFor`）

- 新增 `internal/scanner/file_entry.go`：`FileEntry` 与 `MediaFileFor(dir, relDir, name, itemSeason, primary)`——文件大小/mtime、`.strm` 识别与 URL 读取、外挂字幕列表与 has_sub、容器扩展名、集号/季号（itemSeason 优先）、version_label。
- server `catalog_scan_index.go` 的 `indexFolder` 文件循环头部（约 35 行）替换为一次 `MediaFileFor` 调用，事务/upsert/字幕写入逻辑不动；去掉不再使用的 `nfopkg` 导入。
- `scanner/file_entry_test.go`：本地 mkv 主文件+字幕、strm 非主文件+itemSeason 覆盖、非剧集文件。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 62.7s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 68. 阶段 2：入库行组装迁出（`scanner.ArtworkRows/SubtitleRows/StaleFiles`）

- 新增 `internal/scanner/index_rows.go`：`ArtworkRow`/`ArtworkRows(folder, poster, backdrop)`（相对 folder 的路径，失败回退文件名，缺文件 mtime=0）、`SubtitleRow`/`SubtitleRows(subs)`（格式扩展名与 mtime）、`StaleFile`/`StaleFiles(oldByRel, keep)`（按 rel 排序的差集）。
- server `catalog_scan_index.go` 的 `indexFolder`：字幕写入循环、过期 media_file 删除循环、artwork 重建循环分别改为遍历上述纯函数结果，SQL 语句不变。
- 测试：`scanner/index_rows_test.go`（季目录 ../poster.jpg、缺图 mtime=0、字幕格式/mtime、差集排序）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 75.1s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 69. 阶段 2：版本选择与播放列表窗口迁出（`catalog.PickFile/WindowStart/WindowIndex`）

- 新增 `internal/catalog/window.go`：`PickFile(files, ver)`（rel_path→host_path→唯一 basename→首行）、`WindowStart(pos, total, limit, offset)`（居中 limit/3 与绝对 offset 的夹取规则）、`WindowIndex(rows, pub, pos, start, offset)`（算术下标命中失败则扫描，居中窗口找不到返回 ok=false）。
- server `catalog_play.go`：`catalogPickFile` 改一行委托；`catalogPlaylistWindow` 的 start 计算与 idx 定位改为调用上述函数，SQL 与返回结构不变。
- 测试：`catalog/window_test.go`（五种版本选择分支、窗口夹取边界、下标命中/扫描/缺失）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 99.4s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 70. 阶段 2：PlaybackInfo 解析迁出（`emby.ParsePlaybackInfo/PlaybackPosition`）

- 新增 `internal/emby/playback_info.go`：`PlaybackInfo` 结构 + `ParsePlaybackInfo(d any)`（取 MediaSources[0] 的首个 Video/Audio 流，Codec/ACodec/Container/Width/Height/RunTimeTicks/Id/PlaySessionId）与 `PlaybackPosition(item any)`（UserData.PlaybackPositionTicks）。
- server `emby_media.go` 的 `embyPlay`：内嵌 PlaybackInfo 响应解析约 40 行替换为 `emby.ParsePlaybackInfo` + 回填字段；第二次 Item 请求只保留 `emby.PlaybackPosition(item)`。
- 测试：`emby/playback_info_test.go`（多流选取首个 Video/Audio、nil/畸形响应零值、位置三种类型）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 50.6s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 71. 阶段 2：详情字段推导迁出（`emby.DetailFieldsFor`）

- 新增 `internal/emby/detail.go`：`DetailFields`（Name/Plot/Year/Premiere）+ `DetailFieldsFor(row, nfo)`——plot 取 Overview→NFO plot→outline 并 `store.CleanPlot`；year 取 ProductionYear，falsy 时回退纯数字 NFO year；premiere 取 NFO premiered，row PremiereDate 为 int64/float64 非 0 时按本地时区格式化 `2006-01-02`；name 取 Name，空则 NFO title。
- server `emby_media.go` 的 `embyDetail`：plot/year/premiere/name 三段推导替换为一次 `emby.DetailFieldsFor`。
- 测试：`emby/detail_test.go`（NFO 回退、row 优先、非数字年份丢弃）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 73.3s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 72. 阶段 2：预启动分段计算迁出（`emby.PrestartSegment`）

- 新增 `internal/emby/prestart.go`：`PrestartSegment(startTicks int64, runtimeTicks any) int`——startTicks 为负夹 0；RunTimeTicks（int64/float64）>0 且起点越过片尾时夹到 `total-0.05s`；最后取 `HLSSegIndex` 并下限 0。
- server `emby_playback.go` 的 `embyPlaybackInfo`：`startSec` 夹取 + `hlsSegIndex` 约 15 行替换为一次 `emby.PrestartSegment(startTicks, src["RunTimeTicks"])`，随后 `s.hlsPrestart` 调用不变。
- 测试：`emby/prestart_test.go`（零点/负值、片中位置、越过片尾 int64/float64、未知类型）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 53.1s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 73. 阶段 2：Items 查询解析与列表行 DTO 迁出（`emby.Filters/ParseListQuery/ListItem`、`scanner.DirHasNfoPoster`）

- `internal/emby/list_query.go`：`Filters`（原 server `store.go` 的 `embyFilters` 常量表，server 改为别名 `embyFilters = emby.Filters`）、`ListQuery` + `ParseListQuery(q)`（lib/filter/q 去空白，未知 filter 回退 any，page 1..100000，size 1..60）、`ListItem(row, lib, folder, mdcID, mdcNumber, hasNfo, hasPosterFile)`。
- `internal/scanner/scanutil.go` 新增 `DirHasNfoPoster(dir)`：任一 `.nfo` 与任一含 `poster` 的文件名（小写比较）。
- server `emby_api.go` 的 `embyItems`：查询解析、目录 nfo/poster 探测、item map 组装三处替换为调用；SQL 与缓存键不变。
- 测试：`emby/list_query_test.go`、`scanner/scanutil_test.go` 新增 `TestDirHasNfoPoster`。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 57.7s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 74. 阶段 2：Emby Items 谓词拼装迁出（`libcfg.Service.BuildItemsWhere`）

- `internal/libcfg/libcfg.go` 新增 `BuildItemsWhere(elibs, lib, filterSQL, term) (where, args, badLib)`：`type=5` + `EmbyLibsWhere` + filter 谓词 + 可选 lib 路径前缀 + 可选去 `%`/`_` 的 Name/Path LIKE；lib 不在 elibs 时 badLib=true。
- server `emby_api.go` 的 `embyItems`：原 where/args 拼装与 hitLib 查找整段替换为一次调用，badLib 仍返回 400 `bad lib`。
- 测试：`libcfg_test.go` 新增 `TestBuildItemsWhere`（无 lib、lib+term、未知 lib、无 emby 库）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 64.8s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 75. 阶段 2：Emby 兼容路径与 CORS 判定迁出（`emby.NormalizePath/PublicPath/CORSOriginAllowed`）

- 新增 `internal/emby/compat.go`：`CompatVersion`（原 `embyCompatVersion` 常量）、`NormalizePath(raw)`（剥离多层 `/emby` 前缀并识别根级 Emby 路由）、`PublicPath(p)`（免鉴权路径表）、`CORSOriginAllowed(origin, host)`（仅 `emby-local://app` 与同源 http/https）。
- server `emby_compat.go`：常量与 `normalizeEmbyPath`/`embyPublicPath` 改别名/一行委托，`embyCORS` 的 origin 判定改调 `emby.CORSOriginAllowed`；响应头与 OPTIONS 分支不变。
- 测试：`emby/compat_test.go`（多层前缀/大小写/根级路由/非 Emby 路由、公开路径表、同源与伪造 origin）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 70.3s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 76. 阶段 2：Webhook 日志过滤与端点载荷迁出（`webhook.LogFilterFromQuery/EndpointPayloads`）

- 新增 `internal/webhook/query.go`：`LogFilterFromQuery(q)`（level/category/action/ok/q 原样，since/until 仅取正的 int64）、`EndpointPayloads(eps)`（脱敏端点载荷，`secret_set` 标记，绝不回传 secret）。
- server `webhook_handlers.go`：`webhookLogFilter` 改一行委托；`webhookEndpointsForPayload` 改为取配置后调 `EndpointPayloads`。
- 测试：`webhook/query_test.go`（过滤参数与非法时间、脱敏载荷与 secret 不泄漏）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 51.7s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 77. 阶段 2：字幕流 DTO 迁出（`emby.SubtitleStreams`）

- 新增 `internal/emby/subtitles.go`：`SubtitleStreams(rows, fid, embyID, tok)`——空行返回 nil；Index 从 2 递增；codec 取 format 小写，空则扩展名，非 vtt/ass/ssa 一律 srt；DeliveryUrl `/emby/Videos/{id}/{fid}/Subtitles/{i}/Stream.vtt`（tok 非空加 `?api_key=`）；lang 空回退 `chi`，DisplayTitle 空回退 rel_path；首条 IsDefault。
- server `emby_extra.go` 的 `embySubtitleStreams`：查询后直接 `return emby.SubtitleStreams(rows, fid, embyID, tok)`。
- 测试：`emby/subtitles_test.go`（空行、默认值回退、codec 白名单、URL 带/不带 token、Index/IsDefault）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 68.0s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 78. 阶段 2：改密请求解析与校验迁出（`auth.PasswordChangeFields/ValidatePasswordChange`）

- 新增 `internal/auth/password_change.go`：`PasswordChangeFields(req)`（old/new，new 为空时回退 `new_password` 别名）、`ValidatePasswordChange(old,new)`（old 空或 new 少于 8 位→“新密码至少 8 位”；相同→“新密码不能与旧密码相同”）。
- server `auth_handlers.go` 的 `handleChangePW`：字段提取与两条校验替换为两次调用，后续查库/bcrypt/会话吊销不变。
- 测试：`auth/password_change_test.go`（字段别名与优先级、四条校验分支）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 29 个有测试的包全绿（server 56.3s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。

## 79. 阶段 2：类型/筛选聚合与计数载荷迁出（`emby.GenreNames/GenreItems/FilterFacets/CountsPayload`）

- 新增 `internal/emby/facets.go`：`GenreNames(rows)`（JSON genres 去空白、去重、升序）、`GenreItems(names, serverID)`、`FilterFacets(rows)`（genres + 年份字符串降序）、`CountsPayload(movies, series, episodes)`。
- server `emby_extra.go`：`embyCounts` 改用 `emby.CountsPayload`；`embyGenres` 改用 `emby.GenreNames`+`emby.GenreItems`；`embyFilters` 改用 `emby.FilterFacets`；分页与 SQL 不变。
- 测试：`emby/facets_test.go`（去重/排序/脏 JSON/空行、年份降序、items 字段、Counts 字段）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 52.0s）。
- 运行影响：无（仅本地分支，线上 9216 未动）。


## 80. 阶段 2：虚拟库与显示偏好载荷迁出（`emby.VirtualFolders/DisplayPreferences`）

- 新增 `internal/emby/virtual.go`：`VirtualFolder` 结构体与 `VirtualFolders(libs)`（Id/ItemId=`lib_`+PublicID、Locations 单路径、LibraryOptions 默认关闭实时监控）、`DisplayPreferences(id, client)`（SortBy/SortOrder/图片尺寸/滚动方向等固定偏好，Client 非空才写）。
- server `emby_extra.go`：`embyVirtualFolders` 只负责鉴权、取库列表、解析 PublicID/CollectionType 后调 `emby.VirtualFolders`；`embyDisplayPreferences` 只负责鉴权与取 id/client 后调 `emby.DisplayPreferences`；`emby_extra.go` 现在只剩计数/类型/筛选/字幕 4 组处理函数。
- 测试：`emby/virtual_test.go`（字段映射、空列表非 nil、DisplayPreferences 默认值与 Client 省略/写入）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 72.2s）。
- 运行影响：无（仅本地修改，未推送，线上 9216 未动）。

## 81. 阶段 2：路径→库归属与 strm 索引拼装迁出（`access.LibraryFromRows/StrmURLIndex/StrmURLIndexLegacy/StrmURLSet/StrmBackfillPlan`）

- 新增 `internal/access/paths.go`：`LibraryFromRows(rows)`（取首行 lib）、`StrmURLIndex(rows)`（u/lib 首条优先去重）、`StrmURLIndexLegacy(rows, read)`（host_path/lib 经 read 解析）、`StrmURLSet(paths, read)`（剧集库 .strm URL 集合）、`StrmBackfillPlan(rows, read)`（生成 `{ID,URL}` 更新计划与跳过数）。
- server `library_access.go`：`libraryOfHostPath`/`libraryOfStrmURL` 改调 `access.LibraryFromRows`；`strmURLIndex` 的 SQL 与缓存不动，仅拼装改调 `StrmURLIndex`/`StrmURLIndexLegacy`；`backfillStrmURLs` 分批计划改调 `StrmBackfillPlan`，事务/日志不变；`folderStrmURLAllowed` 改调 `StrmURLSet`。
- 测试：`access/paths_test.go`（空行、首条优先、legacy 去重、URL 集合、回填计划与跳过数）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 94.9s）。
- 运行影响：无（仅本地修改，未推送，线上 9216 未动）。

## 82. 阶段 2：Views 载荷与库类型分类迁出（`emby.LibViews/LibCollectionTypes`）

- 新增 `internal/emby/views.go`：`LibView{Name,PublicID,CollectionType}` 与 `LibViews(libs, serverID)`（CollectionFolder、ImageTags/BackdropImageTags 空、Items/TotalRecordCount/StartIndex/HasMore 包装）；`LibCollectionTypes(rows)`（按 sc/mc 分类：仅剧集 tvshows、仅电影 movies、混合空串）。
- server `emby_views.go`：`embyViews` 仅解析库列表与 PublicID/CollectionType 后调 `emby.LibViews`；`embyLibCollectionType` 的 SQL 与 5 分钟缓存不动，分类循环改调 `emby.LibCollectionTypes`。
- 测试：`emby/views_test.go`（Views 字段与空列表、四类库分类）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 93.9s）。
- 运行影响：无（仅本地修改，未推送，线上 9216 未动）。

## 83. 阶段 2：strm 索引缓存与 folder strm 缓存下沉（`access.StrmIndexCache/FolderStrmCache`）

- 新增 `internal/access/cache.go`：`StrmIndexCache`（60s TTL、`Get/Set`、`BeginBackfill/EndBackfill` 单槽位回填互斥、`Invalidate`）与 `FolderStrmCache`（60s TTL、`Allowed(u, build)` 懒构建）；TTL 常量导出为 `StrmIndexCacheTTL`/`FolderStrmCacheTTL`。
- server：`server_caches.go` 删除两个缓存类型（只保留 overview/mdc/disk 缓存）；`store.go` 字段类型改为 `access.StrmIndexCache`/`access.FolderStrmCache`；`library_access.go` 的 `strmURLIndex`/`backfillStrmURLs`/`folderStrmURLAllowed` 调用方式不变。
- 测试：`access/cache_test.go` 接管原 `server_caches_test.go` 的两个用例（TTL 命中/过期、回填单槽位、失效、folder 懒构建）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 93.9s）。
- 运行影响：无（仅本地修改，未推送，线上 9216 未动）。

## 84. 单条 TMDB 通用刮削（仅正经库，本地未推送）

- 新增 `internal/scraper/tmdb.go`：TMDB v3 客户端（search/detail/图片下载）、`NormTitle`/`YearOf`/`PickResult`（名称全等 +100、包含 +60、年份 0 差 +30 / 1 差 +15 / 其它 -20、vote_count>50 +5，阈值 ≥50）、`SearchCandidates`（标题去括号年份 + 库顶层目录，不取 Season 子目录）。
- 新增 `internal/server/item_scrape.go`：`POST /api/item/scrape`（`permMetadataEdit`），仅允许非 MDC 库；`scrapeKindFor` 按 season_no/series_key/目录 SxxExx/Season 判定 tv/movie；TMDB 结果写入 `data_dir/scrape/{public_id}.json`，图片只下载缺失的 poster/backdrop 到 `data_dir/artwork/{public_id}-{kind}.jpg`，不写媒体目录。
- 新表 `item_override`（catalog schema）：保存 TMDB 结果；`applyOverrideTx` 只补空字段（title/original/overview/year/premiere_date/studio/runtime/genres/actors 与缺失海报/简介标记），`indexFolder` 扫描末尾重放 override，已有元数据/本地图优先不覆盖。
- `catArtworkPath` 本地图找不到时回退 override 海报/背景图；详情返回 `tmdb_scraped`/`tmdb_id`，背景图检查包含 override。
- 配置 `integrations.tmdb.api_key/language/base_url/image_base`，支持 `MMA_TMDB_API_KEY`/`MMA_TMDB_LANGUAGE`；`demo_empty/mma.yaml` 已写入 TMDB key。
- 后台前端：详情弹窗非 MDC 条目显示 TMDB 区块（缺项提示 + 补全按钮）；查缺补漏工作台非 MDC 行新增「TMDB 补全」按钮。
- 测试：`scraper/tmdb_test.go`、`server/item_scrape_test.go`（补缺、图片、重扫重放、MDC 库拒绝）。
- 验证：`gofmt -l` 空，`go vet` 通过，`TMPDIR=/tmp go test -count=1 ./...` 全绿（server 98.8s）；构建部署 9216，实测 `斗破苍穹 (2017)/Season 1` 匹配 TMDB tv 79481 并补全简介等字段，JAV 条目返回 400 正经库限制。
- 运行影响：本地修改未提交/未推送；线上 9216 已运行该构建。

## 85. 分集简介索引与缺项统计（本地未推送）

- `media_file` 新增 `ep_title`/`ep_plot` 列（`EnsureV2Schema` 自动加列）；`indexFolder` 对 `episode_no>0` 或 `season_no>0` 的文件读取同目录 `<stem>.nfo` 的 `EpisodeMeta` 写入；`BackfillEpisodeMeta`（meta `catalog_ep_meta_version=1`）启动时一次性回填历史分集，线上 13,885 集回填 8,493 集有简介、5,392 集缺简介。
- `nfo.pickFolderNfo`：目录级 NFO 优先 `tvshow.nfo`/`movie.nfo`，跳过 `<episodedetails>` 分集 NFO；修复同目录存在分集 NFO 时扫描把第一集标题当成剧名的问题（`NfoInfo`/`NfoFull` 共用）。
- 详情接口优先读 `media_file.ep_title/ep_plot`，空时才回退现场读 NFO，避免 174 集详情反复读文件。
- 缺项统计：`ComputeGapStats` 新增 `episode_total`/`no_ep_plot`/`items_no_ep_plot`；工作台新增「缺分集简介」统计卡与筛选 tab（`filter=ep_plot`，handler 白名单已加），行内显示「缺分集简介 x/y」标签，行数据附带 `ep_count`/`ep_no_plot`。
- 测试：`server/episode_meta_test.go`（索引分集 NFO、目录 NFO 不被分集覆盖、统计与筛选、详情返回分集简介）。
- 验证：`go vet`、全量测试通过；部署 9216，`/api/gaps/stats` 返回 `episode_total=13885 / no_ep_plot=5392 / items_no_ep_plot=702`，`filter=ep_plot` total 702；仙逆详情 174 集中 137 集带简介。
- 运行影响：本地已提交 a042144（未推送）；线上 9216 已运行该构建。


## 86. 分集简介手动补全（TMDB 分集接口 + 分集级覆盖表，本地未推送）

- TMDB 客户端新增 `Season(tvID, season)`（`/tv/{id}/season/{n}`），返回 `TMDBEpisode{EpisodeNumber,SeasonNumber,Name,Overview,AirDate,StillPath}`。
- 新表 `episode_override`（`media_file_id` 主键、`item_id/public_id/season_no/episode_no/title/plot/updated_at`）：只保存 TMDB 分集标题/简介；`applyEpisodeOverrideTx` 在扫描写回 `media_file` 时只补空的 `ep_title`/`ep_plot`，本地 NFO 永远优先。
- 新增 `internal/server/item_scrape_episodes.go`：`scrapeItemEpisodes` 先用 `item_override` 的 tv 匹配，否则 `findTMDBTV` 搜索；按条目内出现的季号拉 TMDB 分季数据，按 `season+episode` 匹配；已有标题/简介不覆盖；单条接口 `POST /api/item/scrape/episodes`（`permMetadataEdit`，仅正经库，MDC 返回 400）。
- 工作台批量：`gaps.StartEpisodeBatch/RunEpisodeBatch`（`POST /api/gaps/batch/episodes`，filter 仅 `ep_plot`，最多 2 并发、默认 30/上限 100；跳过 MDC 与无缺项条目；`BatchJob` 新增 `kind`/`filled` 字段，状态仍走 `/api/gaps/batch/status`）；`gaps.Deps` 新增 `EpisodeFill` 回调，`store.go` 接 `episodeFillForBatch`。
- 前端：后台详情 TMDB 区块在分集条目显示「补分集简介」；工作台非 MDC 且缺分集简介行显示「补分集简介」；`filter=ep_plot` 显示「批量补分集简介」按钮，进度面板支持 `filled` 状态与补全/跳过/失败计数。
- 测试：`server/item_scrape_episodes_test.go`（TMDB mock：本地 NFO 优先、只补空字段、重扫重放 override、二次刮削 filled=0）。
- 验证：`gofmt`/`go vet`/全量 `go test ./...` 全绿（server 123.7s）；部署 9216 实测 `一斩苍穹` 2/2 集补全（TMDB 303287），`一伞烟雨` 24 集中 2 集补全（TMDB 261011），详情返回分集简介；批量接口对 `国漫` 2 条执行正常（无新增时跳过）。
- 运行影响：本地未推送；线上 9216 已运行该构建。


## 87. 整剧 TMDB 手动批量补全（工作台，本地未推送）

- 重构 `item_scrape.go`：抽出 `scrapeItemTMDB(it) (map[string]any, int, string)`，HTTP 处理 `handleItemScrape` 只做参数解析/鉴权/写响应；新增 `itemScrapeForBatch(pub)` 供批量回调。
- `gaps.Deps` 新增 `ItemScrape`；新增 `StartTMDDBatch/RunTMDDBatch`（`POST /api/gaps/batch/tmdb`，filter 仅 `poster/overview/any`，默认 30/上限 100，2 并发；跳过 MDC 条目；`BatchJob.Kind="tmdb"`，`Filled` 记补全条目数）。
- 前端工作台：`缺海报/缺简介/缺任一` 筛选下新增「批量TMDB补全」按钮；进度面板与 toast 支持 `kind=tmdb`。
- 测试：`TestGapBatchTMDBSkipsMDC`（批量调用 TMDB mock，验证 filled 与 overview 落库）。
- 验证：`go vet`、全量 `go test ./...` 全绿（server 79.8s）；部署 9216 实测 `国漫 / 缺简介` 批量 2 条，斗破苍穹 Season 2/3 各补全 8 项。
- 运行影响：本地未推送；线上 9216 已运行该构建。


## 88. 合并李慕婉交付：mdc_add 后清缺项缓存 + MDC 索引首次构建等待（本地未推送）

- 来源：worktree `/vol1/hermes/releases/mma-v2-fix-mdc-cache`，分支 `fix/mdc-gap-cache`，commit `8b1b4ff`（基于 `3bb7de0`），已 fast-forward 合入 `refactor/v2`。
- `server_caches.go`：`mdcItemCache` 新增 `cond`，首次构建进行中时并发 `Get` 等待构建完成并共享结果，不再返回空索引；`Set` 广播唤醒；新增 `TestMdcItemCacheWaitsForInitialBuild`。
- `mdc_item.go`：`mdcItemIndexTTL` 由 60s 调整为 5 分钟（stale-while-revalidate，减少重复构建）。
- `emby_action.go`：`mdc_add` 成功后调用 `s.gapCacheClear()`，避免查缺补漏工作台继续显示旧关联状态。
- 验证：目标测试、`go vet`、全量 `go test ./...` 全绿（server 73.8s）；构建部署 9216，`/healthz` ok。
- 运行影响：本地未推送；线上 9216 已运行 `8b1b4ff`。


## 89. 分集剧照 still（TMDB 分集 still + 本地优先，本地未推送）

- 表结构：`media_file` 新增 `ep_still`；`episode_override` 新增 `still_file`；`EnsureV2Schema` 兼容旧库（先建 `episode_override` 再补列）。
- 分集刮削 `scrapeItemEpisodes`：按季读取 TMDB `still_path`，仅当条目没有本地分集图（`localEpisodeThumb`）且没有已下载剧照时，下载 `w300` 到 `data_dir/artwork/{public_id}-ep{media_file_id}.jpg`，写入 `episode_override.still_file` 并回填 `media_file.ep_still`；本地图/本地 NFO 仍优先；响应新增 `stills` 计数。
- `applyEpisodeOverrideTx` 重扫时同时补空的 `ep_still`。
- `catalog_epthumb.go`：`/api/emby/epthumb` 先返回本地分集图，没有时回退 `media_file.ep_still` 指向的 TMDB 剧照；查看器分集缩略图无需改接口。
- 前端：详情/工作台补分集 toast 增加「剧照 N」。
- 测试：`TestEpisodeScrapeFillsMissingOnly` 增加 mock still 下载、`ep_still` 落库、`/api/emby/epthumb` 回退返回剧照、二次刮削不重复下载。
- 验证：`go vet`、全量 `go test ./...` 全绿（server 69.4s）；部署 9216 实测 `一斩苍穹` 补全 2 集并下载 2 张剧照，`epthumb` 返回 200 image/jpeg（18121B），二次刮削 `filled=0 stills=0`；已有本地分集图的条目（一伞烟雨）stills=0，未覆盖本地图。
- 运行影响：本地未推送；线上 9216 已运行该构建。


## 90. 查缺补漏缓存失效（刮削完成后标签/筛选不更新）

- 现象：JAV 点击「加入刮削」后 MDC 任务成功，工作台行仍显示旧标题、缺海报、未关联 MDC、仍带「加入刮削」按钮；刷新也要等缓存过期。
- 原因：`gaps` 条目列表缓存 5 分钟、快照 10 分钟，`/api/catalog/rescan` 只重扫条目库，没有清 gaps 缓存；MDC 任务行在 manual job 返回后约 1 秒才写入，`mdc_add` 里立刻刷新 MDC 索引也会漏掉新任务。
- 修复：
  - `Catalog.rescanItem` / `rescanLibs` 完成后调用 `invalidateGapCaches(true)`：清 gaps 条目缓存、标记快照过期、同步刷新 MDC 条目索引。
  - 监听器 `scanFolder` 结束时调用 `invalidateGapCaches(false)`：清 gaps 缓存并让 MDC 索引下次读取时异步重建，MDC 写文件后无需手动重扫也能更新。
  - `mdcItemCache` 新增 `Invalidate()`（仅标记过期，不阻塞请求）。
- 测试：新增 `TestRescanItemClearsGapItemsCache`，覆盖移除/恢复海报后 `rescanItem` 立即反映在缺海报列表；全量测试通过。
- 已部署 9216（备份 `.bak-0d16e1b`）；本地未推送。


## 91. 欧美库从 MDC 判定摘出 + 欧美只读工作台（本地未推送）

- 配置：`integrations.western`（enabled/state_file/status_file/metadata_root/manual_sources/retry_failed_s/libraries）→ `runtime.Config` 的 `Western*` 字段；`westernLibrary(lib)` 以配置库名 + root_path 自动识别为准。
- MDC 摘出：`GapJavCond` 排除 `western_lib` 中的库；`mdcLibEligible` 对欧美库返回 false；`catalogItemMap`/`catalogDetail` 合并 `western_lib/state/matched/error/time/title/merged_into` 字段；欧美库 `mdc_add`/`mdc_restart` 返回 409；批量刮削/重启/分集对欧美库返回 400。
- 只读工作台：新增 `internal/server/western.go`，读取 `western_watch_state.json` / `western_status.json`；`gapSyncWesternTables` 写 catalog 侧 `western_lib`/`western_item` 查找表；`/api/gaps/stats` 合并 `western_*` 统计；新增 `GET /api/gaps/western/queues`；`/api/gaps/items` 支持 `western_all|western_done|western_failed|western_unknown|western_missing`。
- 缓存失效：`westernCache` 记录 state/status 文件 mtime+size stamp；`/api/gaps/stats`、`/api/gaps/items` 检测变化后清 gaps 缓存并触发快照重建；快照 TTL 逻辑保持。
- 性能修复（本轮实测发现）：
  - `GapJavCond` 的 `not exists` 相关子查询在 17 万 JAV 条目上退化为 68s；改为 `l.name not in (select name from western_lib)` 后 0.08s。
  - `ComputeGapStats` 分集简介统计从 `item` 驱动 20 万次 `media_file` 索引查找（23s）改为先筛 `media_file` 再 `cross join item`（0.3s）。
  - `gaps.EnsureTables`/`WithTables` 增加 `tablesReady` 快路径，避免每次 `/api/gaps/items` 都执行 DDL 写锁；解决快照重建期间列表请求被锁住 45–60s 的问题。
- 前端：`web/admin/src/gaps.ts` 增加欧美统计卡与筛选 tab（含 `western_done`），stats 加载后 `syncGapTabs()` 重绘。
- 测试：新增 `TestGapWesternReadOnlyWorkbench`（断言 `western_total=326` 场景的单元版：`western_unknown=1`、`jav_total=1`、`mdc_unlinked=0`）、`TestWesternIndexMatchNestedStudio`；`go test ./...` 全绿。
- 线上 9216 实测：`/api/gaps/stats` 返回 `western_total=326/western_done=326/western_missing_any=79/jav_total=170480`，`/api/gaps/western/queues` 返回 pending 队列（`pending_available=true`）；欧美筛选/详情 `western_lib=true,mdc_lib=false,western_state=done`；`mdc_add`/`mdc_restart` 返回 409。线上二进制为本地构建，备份 `.bak-1806ee5`。

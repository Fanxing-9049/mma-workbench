# Changelog

版本号规则：`V<主>.<次>.<补>`，补位只允许 1–9 一位数字；补位满 9 后进位（如 `V1.02.9` → `V1.03.0`）。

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

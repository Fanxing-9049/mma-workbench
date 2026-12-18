# 空数据库 / 空媒体库：会是什么样，怎么配置

结论先说：**服务端不会报错、不会退出，首页会变成首次配置引导，设置页可以正常添加媒体库。**
新装用户完全不需要 Emby，也不需要 MDCNG；只配一个「文件夹库」就能看列表、看详情、直接播放。

---

## 1. 四种「空」的状态对照

| 场景 | 启动 | 首页 | 侧栏 | 设置页 | 播放 |
|---|---|---|---|---|---|
| A. 全新安装：无配置文件、无 Emby DB、无 MDC、媒体目录为空 | 正常监听 9212 | 显示「还没有配置媒体库」3 步引导 + 「去设置添加媒体库」按钮 | MDCNG 组自动隐藏，只留 首页 / Emby 媒体库 / 数据源 / 设置 / 日志 | 运行信息显示 0 个库、Emby 未配置 | — |
| B. 配了文件夹库，但目录为空或路径不存在 | 正常 | 轮播区显示「媒体库还没有内容」提示（检查挂载/路径） | 同上 | 库在列表里，路径可见可改 | 库页显示「这个库没有内容」 |
| C. 有 Emby `library.db`，但库是空的 / 没配 Emby 库 | 正常，`emby_db=true` | 没有库 → 首次引导；有库但 0 条 → 空内容提示 | MDC 仍隐藏 | 运行信息显示 Emby DB 已找到、库 0 个 | — |
| D. 有 Emby DB + 库，但 Emby 服务端关闭 | 正常 | 正常显示轮播、海报、详情 | 正常 | 运行信息：Emby 数据库已找到 · 服务端离线 | **可以播**：自动离线直读 `.strm` / 本地文件，进度存本地 |

自动探测结果可以在「设置 → 运行信息 / 功能开关」和 `GET /api/capabilities` 里看到：

```json
{
  "version": "1.0.1",
  "mdc": false, "mdc_reason": "未找到 mdc_ng.db",
  "emby": false, "emby_db": false, "emby_up": false,
  "libraries": 0, "libraries_folder": 0, "libraries_emby": 0,
  "first_run": true,
  "config_file": "/data/mma.yaml",
  "progress_file": "/data/progress.json",
  "media_roots": []
}
```

- `first_run: true` ⇔ 没有任何媒体库 → 前端首页渲染首次配置引导。
- `mdc: false` → 侧栏 MDCNG 菜单隐藏，`/api/stats`、`/api/tasks` 等返回 404 `mdc_disabled`，页面不请求它们。
- `emby_db: false` → Emby 相关接口返回空数据而不是 500：
  - `GET /api/emby/overview` → `{"total":0,"libs":[]}`
  - `GET /api/emby/items?...` → `{"total":0,"items":[],"error":"未配置 Emby 数据库（library.db）"}`
  - `GET /api/emby/play?id=...` → 404 `{"error":"未配置 Emby 数据库（library.db），请使用文件夹库或在 mma.yaml 配置 integrations.emby.db"}`
  - `GET /api/emby/detail?id=...` → 404 同上
- `emby_db: true` 但 Emby 服务端没开 → `emby_up: false`，播放接口返回 `offline: true` 并直接给可播地址，不需要 Emby 在线。

启动日志（空环境）：

```
[mma-go] version=1.01.15
[config] no config file, using local defaults (config=/data/mma.yaml)
[mma-go] ... config=/data/mma.yaml emby_db= mdc=false
[features] mdc=False source=auto reason=未找到 mdc_ng.db
listening on 0.0.0.0:9212
```

---

## 2. 新装用户怎么配置（不需要 Emby）

### 第 1 步：把视频目录挂进去

Docker（`docker-compose.yml`）：

```yaml
volumes:
  - ./data:/data
  - /你的/视频根目录:/media/115:ro
```

然后在 `./data/mma.yaml` 里配置路径映射（或首次启动后在后台保存，自动生成）：

```yaml
paths:
  path_map:
    /av1/: /media/115/
  disks:
    媒体库: /media/115
```

目录约定（每个片子一个文件夹）：

```
/你的/视频根目录/影片A/
├── 影片A.mp4          # 或 .mkv/.avi/.mov/.ts/.strm
├── 影片A.nfo          # 可选：title/plot/studio/year/actors/genre
├── poster.jpg         # 可选
└── fanart.jpg         # 可选
```

没有 nfo/海报也能播，只是标题显示文件夹名、没有封面。

### 第 2 步：添加文件夹库

1. 打开 `http://IP:9212` → 首页引导按钮「去设置添加媒体库」（或侧栏「设置」）。
2. 「媒体库管理」→「添加媒体库」：
   - 名称：随便填，如 `我的电影`
   - 类型：**文件夹**
   - 路径：点「浏览…」，从 `/av1` 进入（`/av1` = 你挂载的 `/media/115`），选到视频根目录
   - 勾「首页轮播」→ 点「添加」。
3. 回到首页，出现该库的轮播；点卡片 → 详情弹层 → 播放。

### 第 3 步（可选）：接 Emby / MDCNG

- **Emby**：挂载 `library.db`（见 `CONFIGURATION.md` 第 5.2 节），然后在设置里添加 `Emby 库`，路径填 `/Media/115/...`。
  不挂 Emby 也没有任何功能缺失（除了「Emby 媒体库」页和 MDC 回写）。
- **MDCNG**：挂载 `mdc_ng.db` 并保证 9207 API 可达，自动出现 MDCNG 菜单组；否则一直隐藏。

---

## 3. 空环境自检命令

```bash
# 服务活着？
curl -s http://127.0.0.1:9212/api/capabilities

# 当前库列表（空 = []）
curl -s http://127.0.0.1:9212/api/libs

# 空环境不应出现 500
curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:9212/api/emby/overview   # 200
curl -s -o /dev/null -w "%{http_code}\n" "http://127.0.0.1:9212/api/emby/play?id=1234"  # 404 + 中文原因
```

---

## 4. 常见问题

**Q：装完打开一片空白/只有引导，是不是坏了？**
不是。全新实例本来就没有媒体库，按首页 3 步引导配置即可。

**Q：没有 Emby 能用吗？**
能。文件夹库完整支持列表、详情、多版本、播放、进度（本地进度文件）。

**Q：只有 `.strm` 文件（115 网盘）能播吗？**
能。程序读取 `.strm` 里的 URL，经同源代理 `/api/emby/media` 转发（解决浏览器 UA 被 CDN 403 的问题）。
若 URL 指向的 302 服务不在本机可达范围，需要保证容器能访问该 URL（必要时配置 `MMA_PROXY_ALLOW`）。

**Q：为什么某个视频点了播不了？**
浏览器只支持 H.264/AAC 的 mp4（以及部分 webm/VP9）；HEVC/H.265、AC3、不完整的 mp4（`moov atom not found`）无法在浏览器播放，换文件或换支持该编码的客户端。

**Q：配置文件手改坏了怎么办？**
删除/重命名 `mma.yaml` 重启即可回到 0 个库状态（或自动迁移旧 JSON），重新在设置页添加。旧 `mma_config.json` / `mma_system.json` 不会被删除。

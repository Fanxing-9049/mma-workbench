# 配置说明（v2）

MMA v2 使用 **单文件 YAML** 作为主配置；环境变量只做覆盖，Docker 镜像不再写死路径。

## 1. 配置来源与优先级

从高到低：

1. 命令行 `--config /path/mma.yaml`
2. 环境变量 `MMA_*`
3. YAML 配置文件
4. 本地默认值

未指定 `--config` 时，按顺序查找第一个存在的文件：

```
./mma.yaml
./mma.yml
./config/mma.yaml
./config/mma.yml
<程序目录>/mma.yaml
<程序目录>/mma.yml
<程序目录>/config/mma.yaml
<程序目录>/config/mma.yml
/etc/mma/mma.yaml
```

- `MMA_CONFIG` 指向 `.yaml` / `.yml` 时，等同 `--config`。
- 没有任何配置文件时使用默认值：端口 `9212`、数据目录为当前工作目录；首次持久化写入当前目录的 `mma.yaml`。
- 相对路径按 **配置文件所在目录** 解析；没有配置文件时按当前工作目录解析。
- `--config` 或 `MMA_CONFIG` 指向的 YAML 不存在时直接报错退出。
- `--init-config /path/mma.yaml` 生成带注释的示例配置并退出；文件已存在时不会覆盖。

## 2. YAML 示例

```yaml
server:
  host: 0.0.0.0
  port: "9212"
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
    notify_conf: ""
  mdc:
    api: ""
    db: ""
    config: ""
    actor_photos: ""
  ps:
    url: ""
    db: ""
    config: ""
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

libraries:
  - name: 我的电影
    source: folder
    path: /media/115/电影
    home_rail: true
    emby_page: false
```

- 未配置的 Emby / MDCNG / PS / SMB 集成自动关闭，不报错。
- `auth.user` 和 `auth.pass` 同时非空才启用登录。
- 登录会话持久化到 `<storage.data_dir>/mma_sessions.json`（0600），默认 30 天。
- 后台保存媒体库/功能开关时原子写回同一个 YAML（临时文件 + fsync + rename，0600），并保留未识别的自定义字段。
- 过渡期仍兼容 JSON 格式的运行时配置文件（扩展名 `.json`），便于旧数据/测试复用；新部署统一用 YAML。

## 3. 环境变量覆盖

| 变量 | 对应 YAML |
|---|---|
| `MMA_PORT` / `MMA_HOST` | `server.port` / `server.host` |
| `MMA_APP_DIR` | 程序资源目录（默认二进制所在目录） |
| `MMA_DATA_DIR` | `storage.data_dir` |
| `MMA_INDEX_DB` | `storage.index_db` |
| `MMA_CATALOG_DB` | `storage.catalog_db` |
| `MMA_PROGRESS` | `storage.progress` |
| `MMA_PATH_MAP` | `paths.path_map`（`;` 分隔 `k=v`） |
| `MMA_DISKS` | `paths.disks`（`;` 分隔 `k=v`） |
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
| `MMA_NO_EMBY` | `1` 强制禁用 Emby |

布尔环境变量支持 `1/true/on/yes` 与 `0/false/off/no`。

## 4. 路径三态

1. **逻辑/界面路径**：如 `/av1/...`，由 `paths.path_map` 映射到实际目录。
2. **实际/宿主路径**：进程真正能读到的目录，如 `/media/115/...`。
3. **Emby 路径**：Emby `library.db` 里的 `/Media/115/...`，由 `integrations.emby.media_prefix` ↔ `media_host` 转换。

## 5. 本地运行

```bash
# 生成示例配置
./mma -init-config ./mma.yaml

# 启动
./mma --config ./mma.yaml

# 健康检查（无需登录）
./mma --config ./mma.yaml -healthcheck
```

## 6. Docker

镜像不再包含任何路径/端口 ENV。启动时把配置放进挂载的 `/data/mma.yaml`：

```yaml
services:
  mma:
    build: .
    ports:
      - "9212:9212"
    volumes:
      - ./data:/data
      - /path/to/media:/media/115:ro
```

工作目录为 `/data`，默认读取 `/data/mma.yaml`。需要临时覆盖时再传 `MMA_*` 环境变量。

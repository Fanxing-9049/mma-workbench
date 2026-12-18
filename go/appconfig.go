package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ---------------- 统一配置（YAML） ----------------
// 设计目标：
//   1. 本地二进制默认不依赖 Docker 路径；集成未配置时自动关闭。
//   2. 单文件 YAML 为配置源；旧 mma_config.json + mma_system.json 自动迁移。
//   3. 环境变量（MMA_*）仍可覆盖配置文件，方便容器/CI。
//   4. 后台保存写回 YAML，原子替换、权限 0600，并保留未知字段。

type ServerConfig struct {
	Host       string   `yaml:"host,omitempty" json:"host,omitempty"`
	Port       string   `yaml:"port,omitempty" json:"port,omitempty"`
	HTML       string   `yaml:"html,omitempty" json:"html,omitempty"`
	ProxyAllow []string `yaml:"proxy_allow,omitempty" json:"proxy_allow,omitempty"`
}

type StorageConfig struct {
	DataDir   string `yaml:"data_dir,omitempty" json:"data_dir,omitempty"`
	IndexDB   string `yaml:"index_db,omitempty" json:"index_db,omitempty"`
	CatalogDB string `yaml:"catalog_db,omitempty" json:"catalog_db,omitempty"`
	Progress  string `yaml:"progress,omitempty" json:"progress,omitempty"`
}

// StringMap 兼容 YAML 的 key: value 映射，也兼容旧的 "a=b;c=d" 字符串。
type StringMap map[string]string

func (m *StringMap) UnmarshalYAML(node *yaml.Node) error {
	out := StringMap{}
	if node == nil || node.Tag == "!!null" {
		*m = out
		return nil
	}
	if node.Kind == yaml.ScalarNode {
		s := strings.TrimSpace(node.Value)
		if s == "" {
			*m = out
			return nil
		}
		for _, seg := range strings.Split(s, ";") {
			if i := strings.Index(seg, "="); i > 0 {
				k := strings.TrimSpace(seg[:i])
				v := strings.TrimSpace(seg[i+1:])
				if k != "" && v != "" {
					out[k] = v
				}
			}
		}
		*m = out
		return nil
	}
	var raw map[string]string
	if err := node.Decode(&raw); err != nil {
		return err
	}
	for k, v := range raw {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	*m = out
	return nil
}

func (m StringMap) MarshalYAML() (any, error) {
	if len(m) == 0 {
		return map[string]string{}, nil
	}
	return map[string]string(m), nil
}

type PathsConfig struct {
	PathMap         StringMap `yaml:"path_map,omitempty" json:"path_map,omitempty"`
	Disks           StringMap `yaml:"disks,omitempty" json:"disks,omitempty"`
	MdcScrapePrefix string    `yaml:"mdc_scrape_prefix,omitempty" json:"mdc_scrape_prefix,omitempty"`
	MdcMediaPrefix  string    `yaml:"mdc_media_prefix,omitempty" json:"mdc_media_prefix,omitempty"`
}

type AuthConfig struct {
	User string `yaml:"user,omitempty" json:"user,omitempty"`
	Pass string `yaml:"pass,omitempty" json:"pass,omitempty"`
}

type EmbyConfig struct {
	URL         string `yaml:"url,omitempty" json:"url,omitempty"`
	DB          string `yaml:"db,omitempty" json:"db,omitempty"`
	AuthDB      string `yaml:"auth_db,omitempty" json:"auth_db,omitempty"`
	MediaPrefix string `yaml:"media_prefix,omitempty" json:"media_prefix,omitempty"`
	MediaHost   string `yaml:"media_host,omitempty" json:"media_host,omitempty"`
	NotifyConf  string `yaml:"notify_conf,omitempty" json:"notify_conf,omitempty"`
}

type MdcConfig struct {
	API         string `yaml:"api,omitempty" json:"api,omitempty"`
	DB          string `yaml:"db,omitempty" json:"db,omitempty"`
	Config      string `yaml:"config,omitempty" json:"config,omitempty"`
	ActorPhotos string `yaml:"actor_photos,omitempty" json:"actor_photos,omitempty"`
}

type PsConfig struct {
	URL    string `yaml:"url,omitempty" json:"url,omitempty"`
	DB     string `yaml:"db,omitempty" json:"db,omitempty"`
	Config string `yaml:"config,omitempty" json:"config,omitempty"`
}

type SmbConfig struct {
	User   string `yaml:"user,omitempty" json:"user,omitempty"`
	Pass   string `yaml:"pass,omitempty" json:"pass,omitempty"`
	Domain string `yaml:"domain,omitempty" json:"domain,omitempty"`
}

type IntegrationsConfig struct {
	Emby EmbyConfig `yaml:"emby,omitempty" json:"emby,omitempty"`
	Mdc  MdcConfig  `yaml:"mdc,omitempty" json:"mdc,omitempty"`
	Ps   PsConfig   `yaml:"ps,omitempty" json:"ps,omitempty"`
	Smb  SmbConfig  `yaml:"smb,omitempty" json:"smb,omitempty"`
}

type NotificationsConfig struct {
	Enabled    string `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	TgToken    string `yaml:"tg_token,omitempty" json:"tg_token,omitempty"`
	TgChatID   string `yaml:"tg_chat_id,omitempty" json:"tg_chat_id,omitempty"`
	TgProxy    string `yaml:"tg_proxy,omitempty" json:"tg_proxy,omitempty"`
	TgAPIBase  string `yaml:"tg_api_base,omitempty" json:"tg_api_base,omitempty"`
	SendPoster string `yaml:"send_poster,omitempty" json:"send_poster,omitempty"`
	NewItem    string `yaml:"new_item,omitempty" json:"new_item,omitempty"`
	NewEpisode string `yaml:"new_episode,omitempty" json:"new_episode,omitempty"`
}

type CatalogConfig struct {
	Enabled     *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Watch       *bool `yaml:"watch,omitempty" json:"watch,omitempty"`
	SkipScan    *bool `yaml:"skip_scan,omitempty" json:"skip_scan,omitempty"`
	ScanOnStart *bool `yaml:"scan_on_start,omitempty" json:"scan_on_start,omitempty"`
	SeedEmby    *bool `yaml:"seed_emby,omitempty" json:"seed_emby,omitempty"`
	GapsWarm    *bool `yaml:"gaps_warm,omitempty" json:"gaps_warm,omitempty"`
}

type AppFeaturesConfig struct {
	Mdc *bool `yaml:"mdc,omitempty" json:"mdc,omitempty"`
}

type AppConfig struct {
	Server        ServerConfig        `yaml:"server,omitempty" json:"server,omitempty"`
	Storage       StorageConfig       `yaml:"storage,omitempty" json:"storage,omitempty"`
	Paths         PathsConfig         `yaml:"paths,omitempty" json:"paths,omitempty"`
	Auth          AuthConfig          `yaml:"auth,omitempty" json:"auth,omitempty"`
	Integrations  IntegrationsConfig  `yaml:"integrations,omitempty" json:"integrations,omitempty"`
	Notifications NotificationsConfig `yaml:"notifications,omitempty" json:"notifications,omitempty"`
	Catalog       CatalogConfig       `yaml:"catalog,omitempty" json:"catalog,omitempty"`
	Features      AppFeaturesConfig   `yaml:"features,omitempty" json:"features,omitempty"`
	Libraries     []Library           `yaml:"libraries,omitempty" json:"libraries,omitempty"`
	LibCardFields string              `yaml:"lib_card_fields,omitempty" json:"lib_card_fields,omitempty"`
	Raw           map[string]any      `yaml:"-" json:"-"`
}

var (
	AppConfigPath string
	configIsYAML  bool
	appCfg        AppConfig
	appCfgRaw     map[string]any
	appConfigSet  bool

	cliConfigPath     string
	cliInitConfigPath string
)

func isYAMLConfigPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(p)))
	return ext == ".yaml" || ext == ".yml"
}

func legacyDataDir() string {
	return filepath.Clean(envOr("MMA_DATA_DIR", filepath.Join(AppDir, "data")))
}

func legacyLibrariesPath() string {
	if v := strings.TrimSpace(os.Getenv("MMA_CONFIG")); v != "" && !isYAMLConfigPath(v) {
		return v
	}
	return filepath.Join(legacyDataDir(), "mma_config.json")
}

func legacySystemPath() string {
	return envOr("MMA_SYSTEM_CONFIG", filepath.Join(legacyDataDir(), "mma_system.json"))
}

func configDirPath() string {
	if AppConfigPath != "" {
		return filepath.Dir(AppConfigPath)
	}
	return AppDir
}

func resolveConfigRelative(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(configDirPath(), p))
}

func defaultLocalConfig() AppConfig {
	cwd, err := os.Getwd()
	if err != nil || strings.TrimSpace(cwd) == "" {
		cwd = AppDir
	}
	return AppConfig{
		Server: ServerConfig{Host: "0.0.0.0", Port: "9212"},
		Storage: StorageConfig{
			DataDir:   cwd,
			IndexDB:   filepath.Join(cwd, "mma_index.db"),
			CatalogDB: filepath.Join(cwd, "mma_catalog.db"),
			Progress:  filepath.Join(cwd, "progress.json"),
		},
		Integrations: IntegrationsConfig{
			Emby: EmbyConfig{URL: "http://127.0.0.1:8096", MediaPrefix: "/Media/115/", MediaHost: "/media/115/"},
			Mdc:  MdcConfig{API: "http://127.0.0.1:9207"},
			Ps:   PsConfig{URL: "http://127.0.0.1:8080"},
		},
	}
}

// legacyDefaults 保留旧 Docker 版默认值，迁移旧 JSON 时行为不变。
func legacyDefaults() AppConfig {
	d := legacyDataDir()
	return AppConfig{
		Server: ServerConfig{
			Host: envOr("MMA_HOST", "0.0.0.0"),
			Port: envOr("MMA_PORT", "9212"),
			HTML: strings.TrimSpace(os.Getenv("MMA_HTML")),
		},
		Storage: StorageConfig{
			DataDir:   d,
			IndexDB:   envOr("MMA_INDEX_DB", filepath.Join(d, "mma_index.db")),
			CatalogDB: envOr("MMA_CATALOG_DB", filepath.Join(d, "mma_catalog.db")),
			Progress:  envOr("MMA_PROGRESS", filepath.Join(d, "progress.json")),
		},
		Paths: PathsConfig{
			PathMap: StringMap{"/av1/": "/media/115/"},
			Disks:   StringMap{"媒体库": "/media/115"},
		},
		Integrations: IntegrationsConfig{
			Emby: EmbyConfig{
				URL:         "http://emby:8096",
				DB:          "/emby/library.db",
				AuthDB:      "/emby/authentication.db",
				MediaPrefix: "/Media/115/",
				MediaHost:   "/media/115/",
			},
			Mdc: MdcConfig{
				API:         "http://mdc:9207",
				DB:          "/mdc/mdc_ng.db",
				Config:      "/mdc/config.json",
				ActorPhotos: "/mdc/actor_photos",
			},
			Ps: PsConfig{URL: "http://127.0.0.1:8080", DB: "/ps2115/ps.db", Config: "/ps2115/config.yaml"},
		},
	}
}

func configCandidates() []string {
	return []string{
		"mma.yaml",
		"mma.yml",
		filepath.Join("config", "mma.yaml"),
		filepath.Join("config", "mma.yml"),
		filepath.Join(AppDir, "mma.yaml"),
		filepath.Join(AppDir, "mma.yml"),
		filepath.Join(AppDir, "config", "mma.yaml"),
		"/etc/mma/mma.yaml",
	}
}

func loadYAMLConfigFile(path string) (*AppConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := yaml.Unmarshal(b, &raw); err != nil {
			return nil, fmt.Errorf("解析 YAML 失败: %w", err)
		}
	}
	var cfg AppConfig
	if len(strings.TrimSpace(string(b))) > 0 {
		if err := yaml.Unmarshal(b, &cfg); err != nil {
			return nil, fmt.Errorf("解析 YAML 配置失败: %w", err)
		}
	}
	if cfg.Libraries == nil {
		cfg.Libraries = []Library{}
	}
	cfg.Raw = raw
	return &cfg, nil
}

// rawLibrariesFromConfigMap 解析旧 mma_config.json 的 libraries（不依赖全局路径）。
func rawLibrariesFromConfigMap(cfg map[string]any) []Library {
	if cfg == nil {
		return []Library{}
	}
	if arr, ok := cfg["libraries"].([]any); ok {
		out := []Library{}
		for _, x := range arr {
			m, ok := x.(map[string]any)
			if !ok {
				continue
			}
			name := strings.TrimSpace(str(m["name"]))
			src := strings.TrimSpace(str(m["source"]))
			if src == "" {
				src = "emby"
			}
			if src == "smb" {
				src = "folder"
			}
			path := strings.TrimSpace(str(m["path"]))
			if name == "" || path == "" {
				continue
			}
			hr := true
			if v, ok := m["home_rail"].(bool); ok {
				hr = v
			}
			ep := src == "emby"
			if v, ok := m["emby_page"].(bool); ok {
				ep = v
			}
			out = append(out, Library{Name: name, Source: src, Path: path, HomeRail: hr, EmbyPage: ep})
		}
		return out
	}
	// 兼容旧格式 emby.libs / home.rails
	_, hasEmby := cfg["emby"]
	_, hasHome := cfg["home"]
	if !hasEmby && !hasHome {
		return []Library{}
	}
	var eList, hList []string
	if e, ok := cfg["emby"].(map[string]any); ok {
		if arr, ok := e["libs"].([]any); ok {
			for _, x := range arr {
				eList = append(eList, str(x))
			}
		}
	}
	if h, ok := cfg["home"].(map[string]any); ok {
		if arr, ok := h["rails"].([]any); ok {
			for _, x := range arr {
				hList = append(hList, str(x))
			}
		}
	}
	out := []Library{}
	for _, n := range defaultLibNames {
		hr, ep := true, true
		if hasHome {
			hr = containsStr(hList, n)
		}
		if hasEmby {
			ep = containsStr(eList, n)
		}
		out = append(out, Library{Name: n, Source: "emby", Path: defaultLibPath(n), HomeRail: hr, EmbyPage: ep})
	}
	return out
}

func parseStringMapString(s string) StringMap {
	out := StringMap{}
	for _, seg := range strings.Split(s, ";") {
		if i := strings.Index(seg, "="); i > 0 {
			k := strings.TrimSpace(seg[:i])
			v := strings.TrimSpace(seg[i+1:])
			if k != "" && v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func boolFromString(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no":
		return false, true
	}
	return false, false
}

func appConfigFromLegacySystem(m map[string]any, cfg *AppConfig) {
	if m == nil || cfg == nil {
		return
	}
	s := func(k string) string { return strings.TrimSpace(str(m[k])) }
	cfg.Integrations.Emby.URL = s("emby_url")
	cfg.Integrations.Emby.DB = s("emby_db")
	cfg.Integrations.Emby.AuthDB = s("emby_auth_db")
	cfg.Integrations.Emby.MediaPrefix = s("emby_media_prefix")
	cfg.Integrations.Emby.MediaHost = s("emby_media_host")
	cfg.Integrations.Emby.NotifyConf = s("emby_notify_conf")
	cfg.Integrations.Mdc.API = s("mdc_api")
	cfg.Integrations.Mdc.DB = s("mdc_db")
	cfg.Integrations.Mdc.Config = s("mdc_config")
	cfg.Integrations.Mdc.ActorPhotos = s("actor_photos")
	cfg.Integrations.Ps.URL = s("ps_url")
	cfg.Integrations.Ps.DB = s("ps_db")
	cfg.Integrations.Ps.Config = s("ps_config")
	cfg.Integrations.Smb.User = s("smb_user")
	cfg.Integrations.Smb.Pass = s("smb_pass")
	cfg.Integrations.Smb.Domain = s("smb_domain")
	cfg.Paths.MdcScrapePrefix = s("mdc_scrape_prefix")
	cfg.Paths.MdcMediaPrefix = s("mdc_media_prefix")
	if v := s("path_map"); v != "" {
		cfg.Paths.PathMap = parseStringMapString(v)
	}
	if v := s("disks"); v != "" {
		cfg.Paths.Disks = parseStringMapString(v)
	}
	cfg.Notifications.Enabled = s("notify_enabled")
	cfg.Notifications.TgToken = s("tg_token")
	cfg.Notifications.TgChatID = s("tg_chat_id")
	cfg.Notifications.TgProxy = s("tg_proxy")
	cfg.Notifications.TgAPIBase = s("tg_api_base")
	cfg.Notifications.SendPoster = s("notify_send_poster")
	cfg.Notifications.NewItem = s("notify_new_item")
	cfg.Notifications.NewEpisode = s("notify_new_episode")
	cfg.LibCardFields = s("lib_card_fields")
	if f, ok := m["features"].(map[string]any); ok {
		if b, ok := f["mdc"].(bool); ok {
			bb := b
			cfg.Features.Mdc = &bb
		}
	}
	if v, ok := boolFromString(s("catalog_watch")); ok {
		bb := v
		cfg.Catalog.Watch = &bb
	}
}

func migrateLegacyConfig(libPath, sysPath string) (*AppConfig, error) {
	cfg := legacyDefaults()
	if b, err := os.ReadFile(libPath); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err == nil {
			cfg.Libraries = rawLibrariesFromConfigMap(m)
		}
	}
	if b, err := os.ReadFile(sysPath); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err == nil {
			appConfigFromLegacySystem(m, &cfg)
		}
	}
	return &cfg, nil
}

func initAppConfig() error {
	legacyLib := legacyLibrariesPath()
	legacySys := legacySystemPath()
	legacyDir := legacyDataDir()

	path := ""
	explicit := false
	switch {
	case strings.TrimSpace(cliConfigPath) != "":
		path, explicit = strings.TrimSpace(cliConfigPath), true
	case strings.TrimSpace(os.Getenv("MMA_APP_CONFIG")) != "":
		path, explicit = strings.TrimSpace(os.Getenv("MMA_APP_CONFIG")), true
	case strings.TrimSpace(os.Getenv("MMA_CONFIG")) != "" && isYAMLConfigPath(os.Getenv("MMA_CONFIG")):
		path, explicit = strings.TrimSpace(os.Getenv("MMA_CONFIG")), true
	}

	if path != "" {
		abs, _ := filepath.Abs(path)
		path = abs
		if fileExists(path) {
			cfg, err := loadYAMLConfigFile(path)
			if err != nil {
				return err
			}
			AppConfigPath = path
			configIsYAML = true
			applyAppConfigToGlobals(cfg)
			log.Printf("[config] loaded %s", path)
			return nil
		}
		if explicit {
			if fileExists(legacyLib) || fileExists(legacySys) {
				cfg, err := migrateLegacyConfig(legacyLib, legacySys)
				if err != nil {
					return err
				}
				AppConfigPath = path
				configIsYAML = true
				if err := writeAppConfigFile(path, cfg); err != nil {
					return err
				}
				applyAppConfigToGlobals(cfg)
				log.Printf("[config] migrated legacy config -> %s", path)
				return nil
			}
			return fmt.Errorf("配置文件不存在: %s（可用 --init-config %s 生成示例）", path, path)
		}
	}

	// 旧版 MMA_CONFIG 指向 JSON：迁移到数据目录 mma.yaml。
	if v := strings.TrimSpace(os.Getenv("MMA_CONFIG")); v != "" && !isYAMLConfigPath(v) {
		if fileExists(v) || fileExists(legacySys) {
			target := filepath.Join(legacyDir, "mma.yaml")
			cfg, err := migrateLegacyConfig(v, legacySys)
			if err != nil {
				return err
			}
			AppConfigPath = target
			configIsYAML = true
			if err := writeAppConfigFile(target, cfg); err != nil {
				return err
			}
			applyAppConfigToGlobals(cfg)
			log.Printf("[config] migrated legacy config -> %s", target)
			return nil
		}
	}

	for _, c := range configCandidates() {
		if !fileExists(c) {
			continue
		}
		abs, _ := filepath.Abs(c)
		cfg, err := loadYAMLConfigFile(abs)
		if err != nil {
			return err
		}
		AppConfigPath = abs
		configIsYAML = true
		applyAppConfigToGlobals(cfg)
		log.Printf("[config] loaded %s", abs)
		return nil
	}

	if fileExists(legacyLib) || fileExists(legacySys) {
		target := filepath.Join(legacyDir, "mma.yaml")
		cfg, err := migrateLegacyConfig(legacyLib, legacySys)
		if err != nil {
			return err
		}
		AppConfigPath = target
		configIsYAML = true
		if err := writeAppConfigFile(target, cfg); err != nil {
			return err
		}
		applyAppConfigToGlobals(cfg)
		log.Printf("[config] migrated legacy config -> %s", target)
		return nil
	}

	// 没有任何配置文件：使用本地默认值，配置文件放在当前工作目录 mma.yaml，首次保存时创建。
	abs, _ := filepath.Abs("mma.yaml")
	AppConfigPath = abs
	configIsYAML = true
	cfg := defaultLocalConfig()
	applyAppConfigToGlobals(&cfg)
	log.Printf("[config] no config file, using local defaults (config=%s)", abs)
	return nil
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	return keys
}

func pathMapFromStringMap(m StringMap) [][2]string {
	out := [][2]string{}
	for _, k := range sortedMapKeys(m) {
		a := strings.TrimSpace(k)
		b := strings.TrimSpace(m[k])
		if a == "" || b == "" {
			continue
		}
		if !strings.HasSuffix(a, "/") {
			a += "/"
		}
		if !strings.HasSuffix(b, "/") {
			b += "/"
		}
		out = append(out, [2]string{a, b})
	}
	return out
}

func pairsFromStringMap(m StringMap) [][2]string {
	out := [][2]string{}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(m[k]) != "" {
			out = append(out, [2]string{k, m[k]})
		}
	}
	return out
}

func stringMapFromPairs(pairs [][2]string) StringMap {
	out := StringMap{}
	for _, p := range pairs {
		out[p[0]] = p[1]
	}
	return out
}

func applyAppConfigToGlobals(cfg *AppConfig) {
	if cfg == nil {
		return
	}
	// 默认值
	host := firstNonEmpty(cfg.Server.Host, "0.0.0.0")
	port := firstNonEmpty(cfg.Server.Port, "9212")
	Host = envOr("MMA_HOST", host)
	Port = envOr("MMA_PORT", port)

	html := ""
	if strings.TrimSpace(cfg.Server.HTML) != "" {
		html = resolveConfigRelative(cfg.Server.HTML)
	} else {
		html = filepath.Join(AppDir, "mma.html")
	}
	HTMLFile = envOr("MMA_HTML", html)

	dataDir := ""
	if strings.TrimSpace(cfg.Storage.DataDir) != "" {
		dataDir = resolveConfigRelative(cfg.Storage.DataDir)
	} else {
		dataDir = filepath.Join(AppDir, "data")
	}
	DataDir = filepath.Clean(envOr("MMA_DATA_DIR", dataDir))

	indexDB := ""
	if strings.TrimSpace(cfg.Storage.IndexDB) != "" {
		indexDB = resolveConfigRelative(cfg.Storage.IndexDB)
	} else {
		indexDB = filepath.Join(DataDir, "mma_index.db")
	}
	IndexDBPath = filepath.Clean(envOr("MMA_INDEX_DB", indexDB))

	catalogDB := ""
	if strings.TrimSpace(cfg.Storage.CatalogDB) != "" {
		catalogDB = resolveConfigRelative(cfg.Storage.CatalogDB)
	} else {
		catalogDB = filepath.Join(DataDir, "mma_catalog.db")
	}
	CatalogDBPath = filepath.Clean(envOr("MMA_CATALOG_DB", catalogDB))

	progress := ""
	if strings.TrimSpace(cfg.Storage.Progress) != "" {
		progress = resolveConfigRelative(cfg.Storage.Progress)
	} else {
		progress = filepath.Join(DataDir, "progress.json")
	}
	ProgressFile = filepath.Clean(envOr("MMA_PROGRESS", progress))

	ConfigFile = AppConfigPath

	// 路径映射
	if len(cfg.Paths.PathMap) > 0 {
		PathMap = pathMapFromStringMap(cfg.Paths.PathMap)
	} else {
		PathMap = [][2]string{}
	}
	if v := strings.TrimSpace(os.Getenv("MMA_PATH_MAP")); v != "" {
		PathMap = buildPathMap(v)
	}
	if len(cfg.Paths.Disks) > 0 {
		Disks = pairsFromStringMap(cfg.Paths.Disks)
	} else {
		Disks = [][2]string{}
	}
	if v := strings.TrimSpace(os.Getenv("MMA_DISKS")); v != "" {
		Disks = parseKVPairs(v, ";")
	}

	// 代理白名单
	ProxyAllow = map[string]bool{}
	if len(cfg.Server.ProxyAllow) > 0 {
		for _, x := range cfg.Server.ProxyAllow {
			if x = strings.TrimSpace(x); x != "" {
				ProxyAllow[x] = true
			}
		}
	}
	if v := strings.TrimSpace(os.Getenv("MMA_PROXY_ALLOW")); v != "" {
		ProxyAllow = map[string]bool{}
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				ProxyAllow[x] = true
			}
		}
	}

	// 集成
	EmbyURL = strings.TrimRight(envOr("MMA_EMBY_URL", firstNonEmpty(cfg.Integrations.Emby.URL, "http://127.0.0.1:8096")), "/")
	EmbyDB = envOr("MMA_EMBY_DB", cfg.Integrations.Emby.DB)
	AuthDB = envOr("MMA_EMBY_AUTH_DB", cfg.Integrations.Emby.AuthDB)
	EmbyMediaPrefix = envOr("MMA_EMBY_MEDIA_PREFIX", firstNonEmpty(cfg.Integrations.Emby.MediaPrefix, "/Media/115/"))
	EmbyMediaHost = envOr("MMA_EMBY_MEDIA_HOST", firstNonEmpty(cfg.Integrations.Emby.MediaHost, "/media/115/"))
	if EmbyMediaHost != "" && !strings.HasSuffix(EmbyMediaHost, "/") {
		EmbyMediaHost += "/"
	}
	EmbyNotifyConf = envOr("MMA_EMBY_NOTIFY_CONF", cfg.Integrations.Emby.NotifyConf)

	MDCApi = strings.TrimRight(envOr("MMA_MDC_API", firstNonEmpty(cfg.Integrations.Mdc.API, "http://127.0.0.1:9207")), "/")
	DBFile = envOr("MMA_MDC_DB", cfg.Integrations.Mdc.DB)
	ConfigJSON = envOr("MMA_MDC_CONFIG", cfg.Integrations.Mdc.Config)
	ActorPhotos = envOr("MMA_ACTOR_PHOTOS", cfg.Integrations.Mdc.ActorPhotos)

	PSURL = strings.TrimRight(envOr("MMA_PS_URL", firstNonEmpty(cfg.Integrations.Ps.URL, "http://127.0.0.1:8080")), "/")
	PSDB = envOr("MMA_PS_DB", cfg.Integrations.Ps.DB)
	PSConfig = envOr("MMA_PS_CONFIG", cfg.Integrations.Ps.Config)

	// 清理/规范化媒体库路径（依赖上面的全局映射）
	sanitized := make([]Library, 0, len(cfg.Libraries))
	seen := map[string]bool{}
	for _, l := range cfg.Libraries {
		m := map[string]any{
			"name": l.Name, "source": l.Source, "path": l.Path,
			"home_rail": l.HomeRail, "emby_page": l.EmbyPage,
		}
		c := cleanLib(m)
		if c != nil && !seen[c.Name] {
			seen[c.Name] = true
			sanitized = append(sanitized, *c)
		}
	}
	cfg.Libraries = sanitized

	// 同步到旧 sysCfg map，兼容现有接口与通知/SMB/MDC 代码
	cfgMap := appConfigToSysCfg(cfg)
	sysCfgMu.Lock()
	sysCfg = cfgMap
	sysCfgMu.Unlock()

	configMu.Lock()
	appCfg = *cfg
	appCfgRaw = cloneAnyMap(cfg.Raw)
	appCfg.Raw = appCfgRaw
	appConfigSet = true
	configMu.Unlock()
}

func syncAppCfgFromSysCfgLocked() {
	if sysCfg == nil {
		return
	}
	set := func(k string, dst *string) {
		if v, ok := sysCfg[k]; ok {
			*dst = strings.TrimSpace(str(v))
		}
	}
	set("emby_url", &appCfg.Integrations.Emby.URL)
	set("emby_db", &appCfg.Integrations.Emby.DB)
	set("emby_auth_db", &appCfg.Integrations.Emby.AuthDB)
	set("emby_media_prefix", &appCfg.Integrations.Emby.MediaPrefix)
	set("emby_media_host", &appCfg.Integrations.Emby.MediaHost)
	set("emby_notify_conf", &appCfg.Integrations.Emby.NotifyConf)
	set("mdc_api", &appCfg.Integrations.Mdc.API)
	set("mdc_db", &appCfg.Integrations.Mdc.DB)
	set("mdc_config", &appCfg.Integrations.Mdc.Config)
	set("actor_photos", &appCfg.Integrations.Mdc.ActorPhotos)
	set("ps_url", &appCfg.Integrations.Ps.URL)
	set("ps_db", &appCfg.Integrations.Ps.DB)
	set("ps_config", &appCfg.Integrations.Ps.Config)
	set("smb_user", &appCfg.Integrations.Smb.User)
	set("smb_pass", &appCfg.Integrations.Smb.Pass)
	set("smb_domain", &appCfg.Integrations.Smb.Domain)
	set("mdc_scrape_prefix", &appCfg.Paths.MdcScrapePrefix)
	set("mdc_media_prefix", &appCfg.Paths.MdcMediaPrefix)
	set("notify_enabled", &appCfg.Notifications.Enabled)
	set("tg_token", &appCfg.Notifications.TgToken)
	set("tg_chat_id", &appCfg.Notifications.TgChatID)
	set("tg_proxy", &appCfg.Notifications.TgProxy)
	set("tg_api_base", &appCfg.Notifications.TgAPIBase)
	set("notify_send_poster", &appCfg.Notifications.SendPoster)
	set("notify_new_item", &appCfg.Notifications.NewItem)
	set("notify_new_episode", &appCfg.Notifications.NewEpisode)
	set("lib_card_fields", &appCfg.LibCardFields)
	if v, ok := sysCfg["path_map"]; ok {
		appCfg.Paths.PathMap = parseStringMapString(str(v))
	}
	if v, ok := sysCfg["disks"]; ok {
		appCfg.Paths.Disks = parseStringMapString(str(v))
	}
	if v, ok := sysCfg["features"]; ok {
		if f, ok := v.(map[string]any); ok {
			if b, ok := f["mdc"].(bool); ok {
				bb := b
				appCfg.Features.Mdc = &bb
			} else {
				appCfg.Features.Mdc = nil
			}
		} else {
			appCfg.Features.Mdc = nil
		}
	}
	if v, ok := sysCfg["catalog_watch"]; ok {
		if b, ok := boolFromString(str(v)); ok {
			bb := b
			appCfg.Catalog.Watch = &bb
		}
	}
}

func appConfigToSysCfg(cfg *AppConfig) map[string]any {
	m := map[string]any{}
	set := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			m[k] = strings.TrimSpace(v)
		}
	}
	set("emby_url", cfg.Integrations.Emby.URL)
	set("emby_db", cfg.Integrations.Emby.DB)
	set("emby_auth_db", cfg.Integrations.Emby.AuthDB)
	set("emby_media_prefix", cfg.Integrations.Emby.MediaPrefix)
	set("emby_media_host", cfg.Integrations.Emby.MediaHost)
	set("emby_notify_conf", cfg.Integrations.Emby.NotifyConf)
	set("mdc_api", cfg.Integrations.Mdc.API)
	set("mdc_db", cfg.Integrations.Mdc.DB)
	set("mdc_config", cfg.Integrations.Mdc.Config)
	set("actor_photos", cfg.Integrations.Mdc.ActorPhotos)
	set("mdc_scrape_prefix", cfg.Paths.MdcScrapePrefix)
	set("mdc_media_prefix", cfg.Paths.MdcMediaPrefix)
	set("ps_url", cfg.Integrations.Ps.URL)
	set("ps_db", cfg.Integrations.Ps.DB)
	set("ps_config", cfg.Integrations.Ps.Config)
	set("smb_user", cfg.Integrations.Smb.User)
	set("smb_pass", cfg.Integrations.Smb.Pass)
	set("smb_domain", cfg.Integrations.Smb.Domain)
	set("notify_enabled", cfg.Notifications.Enabled)
	set("tg_token", cfg.Notifications.TgToken)
	set("tg_chat_id", cfg.Notifications.TgChatID)
	set("tg_proxy", cfg.Notifications.TgProxy)
	set("tg_api_base", cfg.Notifications.TgAPIBase)
	set("notify_send_poster", cfg.Notifications.SendPoster)
	set("notify_new_item", cfg.Notifications.NewItem)
	set("notify_new_episode", cfg.Notifications.NewEpisode)
	set("lib_card_fields", cfg.LibCardFields)
	if cfg.Features.Mdc != nil {
		m["features"] = map[string]any{"mdc": *cfg.Features.Mdc}
	}
	if cfg.Catalog.Watch != nil {
		if *cfg.Catalog.Watch {
			m["catalog_watch"] = "1"
		} else {
			m["catalog_watch"] = "0"
		}
	}
	return m
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch x := v.(type) {
		case map[string]any:
			out[k] = cloneAnyMap(x)
		case []any:
			cp := make([]any, len(x))
			copy(cp, x)
			out[k] = cp
		default:
			out[k] = v
		}
	}
	return out
}

// mergeConfigMap 把 values 合并到 dst，保留 dst 里未提到的未知字段；空字符串/空 map 表示删除已知键。
func mergeConfigMap(dst map[string]any, values map[string]any) {
	for k, v := range values {
		if sub, ok := v.(map[string]any); ok {
			existing, _ := dst[k].(map[string]any)
			if existing == nil {
				existing = map[string]any{}
			}
			mergeConfigMap(existing, sub)
			if len(existing) > 0 {
				dst[k] = existing
			} else {
				delete(dst, k)
			}
			continue
		}
		if v == nil {
			delete(dst, k)
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			delete(dst, k)
			continue
		}
		if arr, ok := v.([]string); ok && len(arr) == 0 {
			delete(dst, k)
			continue
		}
		if m, ok := v.(map[string]any); ok && len(m) == 0 {
			delete(dst, k)
			continue
		}
		dst[k] = v
	}
}

func boolPtrValue(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

func appConfigToMap(cfg *AppConfig) map[string]any {
	raw := cloneAnyMap(cfg.Raw)
	mergeConfigMap(raw, map[string]any{
		"server": map[string]any{
			"host":        cfg.Server.Host,
			"port":        cfg.Server.Port,
			"html":        cfg.Server.HTML,
			"proxy_allow": cfg.Server.ProxyAllow,
		},
		"storage": map[string]any{
			"data_dir":   cfg.Storage.DataDir,
			"index_db":   cfg.Storage.IndexDB,
			"catalog_db": cfg.Storage.CatalogDB,
			"progress":   cfg.Storage.Progress,
		},
		"paths": map[string]any{
			"path_map":          mapStringAny(cfg.Paths.PathMap),
			"disks":             mapStringAny(cfg.Paths.Disks),
			"mdc_scrape_prefix": cfg.Paths.MdcScrapePrefix,
			"mdc_media_prefix":  cfg.Paths.MdcMediaPrefix,
		},
		"auth": map[string]any{
			"user": cfg.Auth.User,
			"pass": cfg.Auth.Pass,
		},
		"integrations": map[string]any{
			"emby": map[string]any{
				"url":          cfg.Integrations.Emby.URL,
				"db":           cfg.Integrations.Emby.DB,
				"auth_db":      cfg.Integrations.Emby.AuthDB,
				"media_prefix": cfg.Integrations.Emby.MediaPrefix,
				"media_host":   cfg.Integrations.Emby.MediaHost,
				"notify_conf":  cfg.Integrations.Emby.NotifyConf,
			},
			"mdc": map[string]any{
				"api":          cfg.Integrations.Mdc.API,
				"db":           cfg.Integrations.Mdc.DB,
				"config":       cfg.Integrations.Mdc.Config,
				"actor_photos": cfg.Integrations.Mdc.ActorPhotos,
			},
			"ps": map[string]any{
				"url":    cfg.Integrations.Ps.URL,
				"db":     cfg.Integrations.Ps.DB,
				"config": cfg.Integrations.Ps.Config,
			},
			"smb": map[string]any{
				"user":   cfg.Integrations.Smb.User,
				"pass":   cfg.Integrations.Smb.Pass,
				"domain": cfg.Integrations.Smb.Domain,
			},
		},
		"notifications": map[string]any{
			"enabled":     cfg.Notifications.Enabled,
			"tg_token":    cfg.Notifications.TgToken,
			"tg_chat_id":  cfg.Notifications.TgChatID,
			"tg_proxy":    cfg.Notifications.TgProxy,
			"tg_api_base": cfg.Notifications.TgAPIBase,
			"send_poster": cfg.Notifications.SendPoster,
			"new_item":    cfg.Notifications.NewItem,
			"new_episode": cfg.Notifications.NewEpisode,
		},
		"catalog": map[string]any{
			"enabled":       boolPtrValue(cfg.Catalog.Enabled),
			"watch":         boolPtrValue(cfg.Catalog.Watch),
			"skip_scan":     boolPtrValue(cfg.Catalog.SkipScan),
			"scan_on_start": boolPtrValue(cfg.Catalog.ScanOnStart),
			"seed_emby":     boolPtrValue(cfg.Catalog.SeedEmby),
			"gaps_warm":     boolPtrValue(cfg.Catalog.GapsWarm),
		},
		"features": map[string]any{
			"mdc": boolPtrValue(cfg.Features.Mdc),
		},
		"lib_card_fields": cfg.LibCardFields,
	})
	libs := cfg.Libraries
	if libs == nil {
		libs = []Library{}
	}
	raw["libraries"] = libs
	return raw
}

func mapStringAny(m StringMap) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func writeAppConfigFile(path string, cfg *AppConfig) error {
	if cfg == nil {
		return fmt.Errorf("nil config")
	}
	raw := appConfigToMap(cfg)
	b, err := yaml.Marshal(raw)
	if err != nil {
		return err
	}
	if err := writeAtomicFile(path, b, 0600); err != nil {
		return err
	}
	cfg.Raw = cloneAnyMap(raw)
	return nil
}

func saveAppConfigLocked() error {
	if AppConfigPath == "" {
		return fmt.Errorf("config path not set")
	}
	if err := writeAppConfigFile(AppConfigPath, &appCfg); err != nil {
		return err
	}
	appCfgRaw = cloneAnyMap(appCfg.Raw)
	appConfigSet = true
	return nil
}

func appConfigSnapshot() AppConfig {
	configMu.Lock()
	defer configMu.Unlock()
	return appCfg
}

func catalogConfigSnapshot() CatalogConfig {
	configMu.Lock()
	defer configMu.Unlock()
	return appCfg.Catalog
}

func envBoolSetting(key string) (bool, bool) {
	return boolFromString(os.Getenv(key))
}

func catalogEnabledSetting() bool {
	if b, ok := envBoolSetting("MMA_CATALOG"); ok {
		return b
	}
	c := catalogConfigSnapshot()
	if c.Enabled != nil {
		return *c.Enabled
	}
	return true
}

func catalogSkipScanSetting() bool {
	if b, ok := envBoolSetting("MMA_CATALOG_SKIP_SCAN"); ok {
		return b
	}
	c := catalogConfigSnapshot()
	return c.SkipScan != nil && *c.SkipScan
}

func catalogScanOnStartSetting() bool {
	if b, ok := envBoolSetting("MMA_CATALOG_SCAN_ON_START"); ok {
		return b
	}
	c := catalogConfigSnapshot()
	return c.ScanOnStart != nil && *c.ScanOnStart
}

func catalogSeedEmbySetting() bool {
	if b, ok := envBoolSetting("MMA_CATALOG_SEED_EMBY"); ok {
		return b
	}
	c := catalogConfigSnapshot()
	return c.SeedEmby != nil && *c.SeedEmby
}

func catalogGapsWarmSetting() bool {
	if b, ok := envBoolSetting("MMA_GAPS_WARM"); ok {
		return b
	}
	c := catalogConfigSnapshot()
	return c.GapsWarm != nil && *c.GapsWarm
}

func sampleConfig() AppConfig {
	cfg := defaultLocalConfig()
	cfg.Storage = StorageConfig{
		DataDir:   ".",
		IndexDB:   "./mma_index.db",
		CatalogDB: "./mma_catalog.db",
		Progress:  "./progress.json",
	}
	trueVal := true
	falseVal := false
	cfg.Catalog = CatalogConfig{Enabled: &trueVal, Watch: &trueVal, SkipScan: &falseVal, ScanOnStart: &falseVal, SeedEmby: &falseVal, GapsWarm: &falseVal}
	cfg.Libraries = []Library{}
	return cfg
}

func writeSampleConfig(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("配置路径为空")
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		path = filepath.Join(path, "mma.yaml")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if fileExists(abs) {
		return fmt.Errorf("文件已存在: %s", abs)
	}
	cfg := sampleConfig()
	raw := appConfigToMap(&cfg)
	b, err := yaml.Marshal(raw)
	if err != nil {
		return err
	}
	if err := writeAtomicFile(abs, b, 0600); err != nil {
		return err
	}
	fmt.Printf("已生成示例配置: %s\n", abs)
	return nil
}

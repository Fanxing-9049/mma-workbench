// Package config loads MMA's YAML configuration and applies environment overrides.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// FlexString accepts YAML scalars such as `port: "9212"` or `port: 9212`.
type FlexString string

func (f *FlexString) UnmarshalYAML(n *yaml.Node) error {
	if n == nil || n.Kind != yaml.ScalarNode {
		return fmt.Errorf("expected scalar")
	}
	*f = FlexString(n.Value)
	return nil
}

// File is the on-disk YAML schema. Fields mirror docs/CONFIGURATION.md.
type File struct {
	Server        Server        `yaml:"server"`
	Storage       Storage       `yaml:"storage"`
	Paths         Paths         `yaml:"paths"`
	Auth          Auth          `yaml:"auth"`
	Integrations  Integrations  `yaml:"integrations"`
	Notifications Notifications `yaml:"notifications"`
	Catalog       Catalog       `yaml:"catalog"`
	Features      Features      `yaml:"features"`
	Libraries     []Library     `yaml:"libraries"`
}

type Server struct {
	Host       string     `yaml:"host"`
	Port       FlexString `yaml:"port"`
	HTML       string     `yaml:"html"`
	ProxyAllow []string   `yaml:"proxy_allow"`
}

type Storage struct {
	DataDir   string `yaml:"data_dir"`
	IndexDB   string `yaml:"index_db"`
	CatalogDB string `yaml:"catalog_db"`
	// StateDB holds durable state (users, sessions, audit, webhook delivery).
	// It must never be the same file as CatalogDB, which is a rebuildable index.
	StateDB  string `yaml:"state_db"`
	Progress string `yaml:"progress"`
}

type Paths struct {
	PathMap         map[string]string `yaml:"path_map"`
	Disks           map[string]string `yaml:"disks"`
	MdcScrapePrefix string            `yaml:"mdc_scrape_prefix"`
	MdcMediaPrefix  string            `yaml:"mdc_media_prefix"`
}

type Auth struct {
	User string `yaml:"user"`
	Pass string `yaml:"pass"`
}

type Integrations struct {
	Emby    Emby    `yaml:"emby"`
	Mdc     Mdc     `yaml:"mdc"`
	Ps      Ps      `yaml:"ps"`
	Smb     Smb     `yaml:"smb"`
	Tmdb    Tmdb    `yaml:"tmdb"`
	Western Western `yaml:"western"`
}

type Western struct {
	Enabled       bool     `yaml:"enabled"`
	StateFile     string   `yaml:"state_file"`
	StatusFile    string   `yaml:"status_file"`
	MetadataRoot  string   `yaml:"metadata_root"`
	ManualSources string   `yaml:"manual_sources"`
	RetryFailedS  int      `yaml:"retry_failed_s"`
	Libraries     []string `yaml:"libraries"`
}

type Tmdb struct {
	APIKey    string `yaml:"api_key"`
	Language  string `yaml:"language"`
	BaseURL   string `yaml:"base_url"`
	ImageBase string `yaml:"image_base"`
}

type Emby struct {
	URL         string `yaml:"url"`
	DB          string `yaml:"db"`
	AuthDB      string `yaml:"auth_db"`
	MediaPrefix string `yaml:"media_prefix"`
	MediaHost   string `yaml:"media_host"`
	NotifyConf  string `yaml:"notify_conf"`
}

type Mdc struct {
	API         string `yaml:"api"`
	DB          string `yaml:"db"`
	Config      string `yaml:"config"`
	ActorPhotos string `yaml:"actor_photos"`
}

type Ps struct {
	URL    string `yaml:"url"`
	DB     string `yaml:"db"`
	Config string `yaml:"config"`
}

type Smb struct {
	User   string `yaml:"user"`
	Pass   string `yaml:"pass"`
	Domain string `yaml:"domain"`
}

type Notifications struct {
	Enabled    string `yaml:"enabled"`
	TGToken    string `yaml:"tg_token"`
	TGChatID   string `yaml:"tg_chat_id"`
	TGProxy    string `yaml:"tg_proxy"`
	TGAPIBase  string `yaml:"tg_api_base"`
	SendPoster string `yaml:"send_poster"`
	NewItem    string `yaml:"new_item"`
	NewEpisode string `yaml:"new_episode"`
}

type Catalog struct {
	Enabled     bool `yaml:"enabled"`
	Watch       bool `yaml:"watch"`
	SkipScan    bool `yaml:"skip_scan"`
	ScanOnStart bool `yaml:"scan_on_start"`
	SeedEmby    bool `yaml:"seed_emby"`
	GapsWarm    bool `yaml:"gaps_warm"`
}

type Features struct {
	MDC *bool `yaml:"mdc"`
}

type Library struct {
	Name     string `json:"name" yaml:"name"`
	Source   string `json:"source" yaml:"source"`
	Path     string `json:"path" yaml:"path"`
	HomeRail bool   `json:"home_rail" yaml:"home_rail"`
	EmbyPage bool   `json:"emby_page" yaml:"emby_page"`
}

// Default returns sanitized local defaults. No host-specific paths are embedded.
func Default() File {
	return File{
		Server:  Server{Host: "0.0.0.0", Port: "9212"},
		Storage: Storage{DataDir: "."},
		Integrations: Integrations{
			Emby: Emby{
				URL:         "http://127.0.0.1:8096",
				MediaPrefix: "/Media/115/",
				MediaHost:   "/media/115/",
			},
		},
		Catalog: Catalog{Enabled: true, Watch: true},
	}
}

func envRaw(key string) string { return os.Getenv(key) }

func envTrim(key string) string { return strings.TrimSpace(os.Getenv(key)) }

func envSet(key string) (string, bool) {
	v := strings.TrimSpace(os.Getenv(key))
	return v, v != ""
}

func envBool(key string) (bool, bool) {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return false, false
	}
	switch v {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no":
		return false, true
	}
	return false, false
}

func parseKVPairs(text, sep string) map[string]string {
	out := map[string]string{}
	for _, seg := range strings.Split(text, sep) {
		k, v, ok := strings.Cut(seg, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

// ApplyEnv overlays MMA_* environment variables on top of f.
func ApplyEnv(f *File) {
	if v, ok := envSet("MMA_HOST"); ok {
		f.Server.Host = v
	}
	if v, ok := envSet("MMA_PORT"); ok {
		f.Server.Port = FlexString(v)
	}
	if v, ok := envSet("MMA_DATA_DIR"); ok {
		f.Storage.DataDir = v
	}
	if v, ok := envSet("MMA_INDEX_DB"); ok {
		f.Storage.IndexDB = v
	}
	if v, ok := envSet("MMA_CATALOG_DB"); ok {
		f.Storage.CatalogDB = v
	}
	if v, ok := envSet("MMA_STATE_DB"); ok {
		f.Storage.StateDB = v
	}
	if v, ok := envSet("MMA_PROGRESS"); ok {
		f.Storage.Progress = v
	}
	if v, ok := envSet("MMA_PATH_MAP"); ok {
		f.Paths.PathMap = parseKVPairs(v, ";")
	}
	if v, ok := envSet("MMA_DISKS"); ok {
		f.Paths.Disks = parseKVPairs(v, ";")
	}
	if v, ok := envSet("MMA_MDC_SCRAPE_PREFIX"); ok {
		f.Paths.MdcScrapePrefix = v
	}
	if v, ok := envSet("MMA_MDC_MEDIA_PREFIX"); ok {
		f.Paths.MdcMediaPrefix = v
	}
	if v, ok := envSet("MMA_AUTH_USER"); ok {
		f.Auth.User = v
	}
	if v := envRaw("MMA_AUTH_PASS"); v != "" {
		f.Auth.Pass = v
	}
	if v, ok := envSet("MMA_EMBY_URL"); ok {
		f.Integrations.Emby.URL = v
	}
	if v, ok := envSet("MMA_EMBY_DB"); ok {
		f.Integrations.Emby.DB = v
	}
	if v, ok := envSet("MMA_EMBY_AUTH_DB"); ok {
		f.Integrations.Emby.AuthDB = v
	}
	if v, ok := envSet("MMA_EMBY_MEDIA_PREFIX"); ok {
		f.Integrations.Emby.MediaPrefix = v
	}
	if v, ok := envSet("MMA_EMBY_MEDIA_HOST"); ok {
		f.Integrations.Emby.MediaHost = v
	}
	if v, ok := envSet("MMA_EMBY_NOTIFY_CONF"); ok {
		f.Integrations.Emby.NotifyConf = v
	}
	if v, ok := envSet("MMA_MDC_API"); ok {
		f.Integrations.Mdc.API = v
	}
	if v, ok := envSet("MMA_MDC_DB"); ok {
		f.Integrations.Mdc.DB = v
	}
	if v, ok := envSet("MMA_MDC_CONFIG"); ok {
		f.Integrations.Mdc.Config = v
	}
	if v, ok := envSet("MMA_ACTOR_PHOTOS"); ok {
		f.Integrations.Mdc.ActorPhotos = v
	}
	if v, ok := envSet("MMA_TMDB_API_KEY"); ok {
		f.Integrations.Tmdb.APIKey = v
	}
	if v, ok := envSet("MMA_TMDB_LANGUAGE"); ok {
		f.Integrations.Tmdb.Language = v
	}
	if v, ok := envBool("MMA_WESTERN"); ok {
		f.Integrations.Western.Enabled = v
	}
	if v, ok := envSet("MMA_WESTERN_STATE_FILE"); ok {
		f.Integrations.Western.StateFile = v
	}
	if v, ok := envSet("MMA_WESTERN_STATUS_FILE"); ok {
		f.Integrations.Western.StatusFile = v
	}
	if v, ok := envSet("MMA_WESTERN_RETRY_FAILED_S"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			f.Integrations.Western.RetryFailedS = n
		}
	}
	if v, ok := envSet("MMA_WESTERN_METADATA_ROOT"); ok {
		f.Integrations.Western.MetadataRoot = v
	}
	if v, ok := envSet("MMA_WESTERN_MANUAL_SOURCES"); ok {
		f.Integrations.Western.ManualSources = v
	}
	if v, ok := envSet("MMA_WESTERN_LIBRARIES"); ok {
		f.Integrations.Western.Libraries = nil
		for _, n := range strings.Split(v, ",") {
			if n = strings.TrimSpace(n); n != "" {
				f.Integrations.Western.Libraries = append(f.Integrations.Western.Libraries, n)
			}
		}
	}
	if v, ok := envSet("MMA_PS_URL"); ok {
		f.Integrations.Ps.URL = v
	}
	if v, ok := envSet("MMA_PS_DB"); ok {
		f.Integrations.Ps.DB = v
	}
	if v, ok := envSet("MMA_PS_CONFIG"); ok {
		f.Integrations.Ps.Config = v
	}
	if v, ok := envSet("MMA_SMB_USER"); ok {
		f.Integrations.Smb.User = v
	}
	if v := envRaw("MMA_SMB_PASS"); v != "" {
		f.Integrations.Smb.Pass = v
	}
	if v, ok := envSet("MMA_SMB_DOMAIN"); ok {
		f.Integrations.Smb.Domain = v
	}
	if v, ok := envBool("MMA_CATALOG"); ok {
		f.Catalog.Enabled = v
	}
	if v, ok := envBool("MMA_CATALOG_WATCH"); ok {
		f.Catalog.Watch = v
	}
	if v, ok := envBool("MMA_CATALOG_SKIP_SCAN"); ok {
		f.Catalog.SkipScan = v
	}
	if v, ok := envBool("MMA_CATALOG_SCAN_ON_START"); ok {
		f.Catalog.ScanOnStart = v
	}
	if v, ok := envBool("MMA_CATALOG_SEED_EMBY"); ok {
		f.Catalog.SeedEmby = v
	}
	if v, ok := envBool("MMA_GAPS_WARM"); ok {
		f.Catalog.GapsWarm = v
	}
	if v, ok := envBool("MMA_MDC"); ok {
		f.Features.MDC = &v
	}
	if v, ok := envSet("MMA_PROXY_ALLOW"); ok {
		f.Server.ProxyAllow = nil
		for _, h := range strings.Split(v, ",") {
			if h = strings.TrimSpace(h); h != "" {
				f.Server.ProxyAllow = append(f.Server.ProxyAllow, h)
			}
		}
	}
}

// Resolve turns relative paths into absolute paths based on baseDir.
func Resolve(f *File, baseDir string) {
	if baseDir == "" {
		baseDir = "."
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		absBase = baseDir
	}
	resolve := func(p string) string {
		if p == "" {
			return ""
		}
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Clean(filepath.Join(absBase, p))
	}
	f.Server.HTML = resolve(f.Server.HTML)
	f.Storage.DataDir = resolve(f.Storage.DataDir)
	if f.Storage.DataDir == "" {
		f.Storage.DataDir = absBase
	}
	f.Storage.IndexDB = resolve(f.Storage.IndexDB)
	if f.Storage.IndexDB == "" {
		f.Storage.IndexDB = filepath.Join(f.Storage.DataDir, "mma_index.db")
	}
	f.Storage.CatalogDB = resolve(f.Storage.CatalogDB)
	if f.Storage.CatalogDB == "" {
		f.Storage.CatalogDB = filepath.Join(f.Storage.DataDir, "mma_catalog.db")
	}
	f.Storage.StateDB = resolve(f.Storage.StateDB)
	if f.Storage.StateDB == "" {
		f.Storage.StateDB = filepath.Join(f.Storage.DataDir, "mma_state.db")
	}
	if f.Storage.Progress == "" {
		f.Storage.Progress = filepath.Join(f.Storage.DataDir, "progress.json")
	} else {
		f.Storage.Progress = resolve(f.Storage.Progress)
	}
	for k, v := range f.Paths.PathMap {
		f.Paths.PathMap[k] = resolve(v)
	}
	for k, v := range f.Paths.Disks {
		f.Paths.Disks[k] = resolve(v)
	}
	f.Paths.MdcScrapePrefix = resolve(f.Paths.MdcScrapePrefix)
	f.Paths.MdcMediaPrefix = resolve(f.Paths.MdcMediaPrefix)
	f.Integrations.Emby.DB = resolve(f.Integrations.Emby.DB)
	f.Integrations.Emby.AuthDB = resolve(f.Integrations.Emby.AuthDB)
	f.Integrations.Emby.MediaHost = resolve(f.Integrations.Emby.MediaHost)
	f.Integrations.Emby.NotifyConf = resolve(f.Integrations.Emby.NotifyConf)
	f.Integrations.Mdc.DB = resolve(f.Integrations.Mdc.DB)
	f.Integrations.Mdc.Config = resolve(f.Integrations.Mdc.Config)
	f.Integrations.Mdc.ActorPhotos = resolve(f.Integrations.Mdc.ActorPhotos)
	f.Integrations.Ps.DB = resolve(f.Integrations.Ps.DB)
	f.Integrations.Ps.Config = resolve(f.Integrations.Ps.Config)
	f.Integrations.Western.StateFile = resolve(f.Integrations.Western.StateFile)
	f.Integrations.Western.StatusFile = resolve(f.Integrations.Western.StatusFile)
	if f.Integrations.Western.StatusFile == "" && f.Integrations.Western.StateFile != "" {
		f.Integrations.Western.StatusFile = filepath.Join(filepath.Dir(f.Integrations.Western.StateFile), "western_status.json")
	}
	if f.Integrations.Western.RetryFailedS <= 0 {
		f.Integrations.Western.RetryFailedS = 3600
	}
	f.Integrations.Western.MetadataRoot = resolve(f.Integrations.Western.MetadataRoot)
	f.Integrations.Western.ManualSources = resolve(f.Integrations.Western.ManualSources)
	for i := range f.Libraries {
		f.Libraries[i].Path = resolve(f.Libraries[i].Path)
	}
}

// Options controls Load.
type Options struct {
	Path   string // explicit --config path
	AppDir string
	Cwd    string
}

func isYAMLPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".yaml" || ext == ".yml"
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// Load resolves the config file, parses YAML, applies env overrides and resolves paths.
// It returns the config and the absolute path that should be used for persistence.
func Load(opts Options) (File, string, error) {
	cwd := opts.Cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			cwd = "."
		}
	}
	cwd, _ = filepath.Abs(cwd)
	appDir := opts.AppDir
	if appDir == "" {
		if exe, err := os.Executable(); err == nil {
			appDir = filepath.Dir(exe)
		} else {
			appDir = cwd
		}
	}
	appDir, _ = filepath.Abs(appDir)

	path := ""
	explicit := false
	if strings.TrimSpace(opts.Path) != "" {
		path = opts.Path
		explicit = true
	} else if v := envTrim("MMA_CONFIG"); v != "" && isYAMLPath(v) {
		path = v
		explicit = true
	} else {
		cands := []string{
			filepath.Join(cwd, "mma.yaml"),
			filepath.Join(cwd, "mma.yml"),
			filepath.Join(cwd, "config", "mma.yaml"),
			filepath.Join(cwd, "config", "mma.yml"),
			filepath.Join(appDir, "mma.yaml"),
			filepath.Join(appDir, "mma.yml"),
			filepath.Join(appDir, "config", "mma.yaml"),
			filepath.Join(appDir, "config", "mma.yml"),
			"/etc/mma/mma.yaml",
		}
		for _, c := range cands {
			if fileExists(c) {
				path = c
				break
			}
		}
	}

	if explicit {
		abs, err := filepath.Abs(path)
		if err != nil {
			return File{}, "", err
		}
		if !fileExists(abs) {
			return File{}, "", fmt.Errorf("配置文件不存在: %s", path)
		}
		path = abs
	}

	f := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return File{}, "", err
		}
		if err := yaml.Unmarshal(b, &f); err != nil {
			return File{}, "", fmt.Errorf("解析配置文件失败 %s: %w", path, err)
		}
	}
	ApplyEnv(&f)
	baseDir := cwd
	if path != "" {
		baseDir = filepath.Dir(path)
	}
	Resolve(&f, baseDir)
	if err := f.Validate(); err != nil {
		return File{}, "", fmt.Errorf("配置校验失败: %w", err)
	}
	if path == "" {
		path = filepath.Join(cwd, "mma.yaml")
	}
	return f, path, nil
}

// Validate checks the resolved configuration for values that would break
// startup or silently mix durable state with the rebuildable catalog index.
func (f *File) Validate() error {
	port := PortInt(f.Server.Port, 0)
	if port < 1 || port > 65535 {
		return fmt.Errorf("server.port 必须在 1-65535 之间，当前为 %q", f.Server.Port)
	}
	if strings.TrimSpace(f.Storage.DataDir) == "" {
		return fmt.Errorf("storage.data_dir 不能为空")
	}
	if f.Storage.CatalogDB != "" && f.Storage.StateDB != "" &&
		filepath.Clean(f.Storage.CatalogDB) == filepath.Clean(f.Storage.StateDB) {
		return fmt.Errorf("storage.state_db 不能与 storage.catalog_db 指向同一文件: %s", f.Storage.CatalogDB)
	}
	if strings.TrimSpace(f.Server.Host) == "" {
		return fmt.Errorf("server.host 不能为空")
	}
	return nil
}

// InitSample writes a commented example config. It refuses to overwrite an existing file.
func InitSample(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("配置文件已存在: %s", path)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(SampleYAML), 0o600)
}

// SortedKeys returns map keys sorted for deterministic conversion.
func SortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// PortInt parses the flexible port field.
func PortInt(s FlexString, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(string(s)))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

const SampleYAML = `# MMA 配置文件
server:
  host: 0.0.0.0
  port: "9212"
  proxy_allow: []

storage:
  data_dir: .
  index_db: ./mma_index.db
  catalog_db: ./mma_catalog.db
  state_db: ./mma_state.db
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
    db: ""
    auth_db: ""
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
  mdc: null

libraries: []
`

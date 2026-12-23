package config

import (
	"mma/internal/store"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Config mirrors the resolved runtime configuration used by the server.
type Config struct {
	Version              string
	Port                 int
	Host                 string
	AppDir               string
	DataDir              string
	ConfigFile           string
	ProgressFile         string
	CatalogDB            string
	StateDB              string
	CatalogEnabled       bool
	CatalogWatch         bool
	CatalogSkipScan      bool
	CatalogScanOnStart   bool
	MdcDB                string
	MdcAPI               string
	ActorPhotos          string
	MdcConfig            string
	PathMap              []PathMapEntry
	Disks                []DiskEntry
	EmbyURL              string
	EmbyDB               string
	EmbyAuthDB           string
	PsDB                 string
	EmbyMediaPrefix      string
	EmbyMediaHost        string
	ProxyAllow           map[string]bool
	NoEmby               bool
	AuthUser             string
	AuthPass             string
	TmdbAPIKey           string
	TmdbLanguage         string
	TmdbBaseURL          string
	TmdbImageBase        string
	WesternEnabled       bool
	WesternStateFile     string
	WesternStatusFile    string
	WesternRetryFailedS  int
	WesternMetadataRoot  string
	WesternManualSources string
	WesternLibraries     []string
}

// PathMapEntry maps a container/display path prefix to a host path prefix.
type PathMapEntry struct {
	Container string `json:"container"`
	Host      string `json:"host"`
}

// DiskEntry is a named storage root reported by /api/config and /api/overview.
type DiskEntry struct {
	Name string
	Host string
}

func EnvOr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

func EnvIntOr(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

// ParseKVPairs splits "k=v;k2=v2" into ordered pairs (first '=' splits, empty sides skipped).
func ParseKVPairs(text, sep string) []DiskEntry {
	var out []DiskEntry
	for _, seg := range strings.Split(text, sep) {
		k, v, ok := strings.Cut(seg, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k != "" && v != "" {
			out = append(out, DiskEntry{Name: k, Host: v})
		}
	}
	return out
}

func ExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		if wd, err := os.Getwd(); err == nil {
			return wd
		}
		return "."
	}
	return filepath.Dir(exe)
}

// DefaultConfig builds the runtime config from sanitized defaults plus env overrides.
// It does not read a YAML file; use LoadConfig for the normal startup path.
func DefaultConfig() Config {
	f := Default()
	ApplyEnv(&f)
	cwd, _ := os.Getwd()
	Resolve(&f, cwd)
	cfgPath := filepath.Join(f.Storage.DataDir, "mma.yaml")
	if v := strings.TrimSpace(os.Getenv("MMA_CONFIG")); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			cfgPath = abs
		}
	}
	return ConfigToServer(f, cfgPath, EnvOr("MMA_APP_DIR", ExeDir()))
}

// LoadConfig loads YAML configuration (explicit --config, MMA_CONFIG, or search path),
// applies environment overrides, and converts it to the server runtime
func LoadConfig(path string) (Config, error) {
	cwd, _ := os.Getwd()
	appDir := EnvOr("MMA_APP_DIR", ExeDir())
	f, cfgPath, err := Load(Options{Path: path, AppDir: appDir, Cwd: cwd})
	if err != nil {
		return Config{}, err
	}
	return ConfigToServer(f, cfgPath, appDir), nil
}

func ConfigToServer(f File, cfgPath, appDir string) Config {
	proxyAllow := map[string]bool{}
	for _, h := range f.Server.ProxyAllow {
		if h = strings.TrimSpace(h); h != "" {
			proxyAllow[h] = true
		}
	}
	pmKeys := SortedKeys(f.Paths.PathMap)
	sort.SliceStable(pmKeys, func(i, j int) bool {
		if len(pmKeys[i]) != len(pmKeys[j]) {
			return len(pmKeys[i]) > len(pmKeys[j])
		}
		return pmKeys[i] < pmKeys[j]
	})
	pathMap := make([]PathMapEntry, 0, len(pmKeys))
	for _, k := range pmKeys {
		c, h := k, f.Paths.PathMap[k]
		if c == "" || h == "" {
			continue
		}
		if !strings.HasSuffix(c, "/") {
			c += "/"
		}
		if !strings.HasSuffix(h, "/") {
			h += "/"
		}
		pathMap = append(pathMap, PathMapEntry{Container: c, Host: h})
	}
	disks := make([]DiskEntry, 0, len(f.Paths.Disks))
	for _, k := range SortedKeys(f.Paths.Disks) {
		if v := f.Paths.Disks[k]; v != "" {
			disks = append(disks, DiskEntry{Name: k, Host: v})
		}
	}
	cfg := Config{
		Version:              "1.03.3",
		Port:                 PortInt(f.Server.Port, 9212),
		Host:                 strings.TrimSpace(f.Server.Host),
		AppDir:               appDir,
		DataDir:              f.Storage.DataDir,
		ConfigFile:           cfgPath,
		ProgressFile:         f.Storage.Progress,
		CatalogDB:            f.Storage.CatalogDB,
		StateDB:              f.Storage.StateDB,
		CatalogEnabled:       f.Catalog.Enabled,
		CatalogWatch:         f.Catalog.Watch,
		CatalogSkipScan:      f.Catalog.SkipScan,
		CatalogScanOnStart:   f.Catalog.ScanOnStart,
		MdcDB:                f.Integrations.Mdc.DB,
		MdcAPI:               f.Integrations.Mdc.API,
		ActorPhotos:          f.Integrations.Mdc.ActorPhotos,
		MdcConfig:            f.Integrations.Mdc.Config,
		PathMap:              pathMap,
		Disks:                disks,
		EmbyURL:              strings.TrimRight(f.Integrations.Emby.URL, "/"),
		EmbyDB:               f.Integrations.Emby.DB,
		EmbyAuthDB:           f.Integrations.Emby.AuthDB,
		PsDB:                 f.Integrations.Ps.DB,
		EmbyMediaPrefix:      f.Integrations.Emby.MediaPrefix,
		EmbyMediaHost:        f.Integrations.Emby.MediaHost,
		ProxyAllow:           proxyAllow,
		NoEmby:               os.Getenv("MMA_NO_EMBY") == "1" || (f.Integrations.Emby.URL == "" && f.Integrations.Emby.DB == ""),
		AuthUser:             strings.TrimSpace(f.Auth.User),
		AuthPass:             f.Auth.Pass,
		TmdbAPIKey:           strings.TrimSpace(f.Integrations.Tmdb.APIKey),
		TmdbLanguage:         strings.TrimSpace(f.Integrations.Tmdb.Language),
		TmdbBaseURL:          strings.TrimSpace(f.Integrations.Tmdb.BaseURL),
		TmdbImageBase:        strings.TrimSpace(f.Integrations.Tmdb.ImageBase),
		WesternEnabled:       f.Integrations.Western.Enabled,
		WesternStateFile:     f.Integrations.Western.StateFile,
		WesternStatusFile:    f.Integrations.Western.StatusFile,
		WesternRetryFailedS:  f.Integrations.Western.RetryFailedS,
		WesternMetadataRoot:  f.Integrations.Western.MetadataRoot,
		WesternManualSources: f.Integrations.Western.ManualSources,
		WesternLibraries:     f.Integrations.Western.Libraries,
	}
	if cfg.Host == "" {
		cfg.Host = "0.0.0.0"
	}
	if cfg.EmbyMediaPrefix == "" {
		cfg.EmbyMediaPrefix = "/Media/115/"
	}
	if cfg.EmbyMediaHost == "" {
		cfg.EmbyMediaHost = "/media/115/"
	}
	return cfg
}

// ApplySystemMap applies persisted "system" section overrides onto c.
func ApplySystemMap(c *Config, m map[string]any) {
	if v := strings.TrimSpace(store.PyStr(m["emby_url"])); v != "" {
		c.EmbyURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_db"])); v != "" {
		c.EmbyDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_auth_db"])); v != "" {
		c.EmbyAuthDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_media_prefix"])); v != "" {
		c.EmbyMediaPrefix = v
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_media_host"])); v != "" {
		c.EmbyMediaHost = v
		if !strings.HasSuffix(c.EmbyMediaHost, "/") {
			c.EmbyMediaHost += "/"
		}
	}
	if v := strings.TrimSpace(store.PyStr(m["mdc_api"])); v != "" {
		c.MdcAPI = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(store.PyStr(m["mdc_db"])); v != "" {
		c.MdcDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["mdc_config"])); v != "" {
		c.MdcConfig = v
	}
	if v := strings.TrimSpace(store.PyStr(m["actor_photos"])); v != "" {
		c.ActorPhotos = v
	}
	if v := strings.TrimSpace(store.PyStr(m["ps_db"])); v != "" {
		c.PsDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["path_map"])); v != "" {
		pm := []PathMapEntry{}
		for _, e := range ParseKVPairs(v, ";") {
			pm = append(pm, PathMapEntry{Container: e.Name, Host: e.Host})
		}
		c.PathMap = pm
	}
	if v := strings.TrimSpace(store.PyStr(m["disks"])); v != "" {
		c.Disks = ParseKVPairs(v, ";")
	}
}

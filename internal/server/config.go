package server

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"mma/internal/config"
	"mma/internal/store"
)

// Config mirrors the resolved runtime configuration used by the server.
type Config struct {
	Version            string
	Port               int
	Host               string
	AppDir             string
	DataDir            string
	ConfigFile         string
	ProgressFile       string
	CatalogDB          string
	StateDB            string
	CatalogEnabled     bool
	CatalogWatch       bool
	CatalogSkipScan    bool
	CatalogScanOnStart bool
	MdcDB              string
	MdcAPI             string
	ActorPhotos        string
	MdcConfig          string
	PathMap            []PathMapEntry
	Disks              []DiskEntry
	EmbyURL            string
	EmbyDB             string
	EmbyAuthDB         string
	PsDB               string
	EmbyMediaPrefix    string
	EmbyMediaHost      string
	ProxyAllow         map[string]bool
	NoEmby             bool
	AuthUser           string
	AuthPass           string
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

// Library is one configured media library.
type Library struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	Path     string `json:"path"`
	HomeRail bool   `json:"home_rail"`
	EmbyPage bool   `json:"emby_page"`
}

func envOr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return v
	}
	return def
}

func envIntOr(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

// parseKVPairs splits "k=v;k2=v2" into ordered pairs (first '=' splits, empty sides skipped).
func parseKVPairs(text, sep string) []DiskEntry {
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

func exeDir() string {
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
	f := config.Default()
	config.ApplyEnv(&f)
	cwd, _ := os.Getwd()
	config.Resolve(&f, cwd)
	cfgPath := filepath.Join(f.Storage.DataDir, "mma.yaml")
	if v := strings.TrimSpace(os.Getenv("MMA_CONFIG")); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			cfgPath = abs
		}
	}
	return configToServer(f, cfgPath, envOr("MMA_APP_DIR", exeDir()))
}

// LoadConfig loads YAML configuration (explicit --config, MMA_CONFIG, or search path),
// applies environment overrides, and converts it to the server runtime config.
func LoadConfig(path string) (Config, error) {
	cwd, _ := os.Getwd()
	appDir := envOr("MMA_APP_DIR", exeDir())
	f, cfgPath, err := config.Load(config.Options{Path: path, AppDir: appDir, Cwd: cwd})
	if err != nil {
		return Config{}, err
	}
	return configToServer(f, cfgPath, appDir), nil
}

func configToServer(f config.File, cfgPath, appDir string) Config {
	proxyAllow := map[string]bool{}
	for _, h := range f.Server.ProxyAllow {
		if h = strings.TrimSpace(h); h != "" {
			proxyAllow[h] = true
		}
	}
	pmKeys := config.SortedKeys(f.Paths.PathMap)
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
	for _, k := range config.SortedKeys(f.Paths.Disks) {
		if v := f.Paths.Disks[k]; v != "" {
			disks = append(disks, DiskEntry{Name: k, Host: v})
		}
	}
	cfg := Config{
		Version:            "1.02.9",
		Port:               config.PortInt(f.Server.Port, 9212),
		Host:               strings.TrimSpace(f.Server.Host),
		AppDir:             appDir,
		DataDir:            f.Storage.DataDir,
		ConfigFile:         cfgPath,
		ProgressFile:       f.Storage.Progress,
		CatalogDB:          f.Storage.CatalogDB,
		StateDB:            f.Storage.StateDB,
		CatalogEnabled:     f.Catalog.Enabled,
		CatalogWatch:       f.Catalog.Watch,
		CatalogSkipScan:    f.Catalog.SkipScan,
		CatalogScanOnStart: f.Catalog.ScanOnStart,
		MdcDB:              f.Integrations.Mdc.DB,
		MdcAPI:             f.Integrations.Mdc.API,
		ActorPhotos:        f.Integrations.Mdc.ActorPhotos,
		MdcConfig:          f.Integrations.Mdc.Config,
		PathMap:            pathMap,
		Disks:              disks,
		EmbyURL:            strings.TrimRight(f.Integrations.Emby.URL, "/"),
		EmbyDB:             f.Integrations.Emby.DB,
		EmbyAuthDB:         f.Integrations.Emby.AuthDB,
		PsDB:               f.Integrations.Ps.DB,
		EmbyMediaPrefix:    f.Integrations.Emby.MediaPrefix,
		EmbyMediaHost:      f.Integrations.Emby.MediaHost,
		ProxyAllow:         proxyAllow,
		NoEmby:             os.Getenv("MMA_NO_EMBY") == "1" || (f.Integrations.Emby.URL == "" && f.Integrations.Emby.DB == ""),
		AuthUser:           strings.TrimSpace(f.Auth.User),
		AuthPass:           f.Auth.Pass,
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

// ---- Python-like helpers for untyped JSON maps ----

func pyTruthy(v any) bool { return store.PyTruthy(v) }

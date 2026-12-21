package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
	"mma/internal/config"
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
		Version:            "1.02.8",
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

// ---- config file (mma_config.json) ----

// configStore guards read-modify-write of mma_config.json.
type configStore struct {
	mu   sync.Mutex
	path string
}

func (c *configStore) load() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadLocked()
}

func (c *configStore) loadLocked() map[string]any {
	b, err := os.ReadFile(c.path)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if strings.EqualFold(filepath.Ext(c.path), ".json") {
		if err := json.Unmarshal(b, &d); err != nil || d == nil {
			return map[string]any{}
		}
		return d
	}
	if err := yaml.Unmarshal(b, &d); err != nil || d == nil {
		if err := json.Unmarshal(b, &d); err != nil || d == nil {
			return map[string]any{}
		}
	}
	return d
}

func (c *configStore) save(d map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveLocked(d)
}

func (c *configStore) saveLocked(d map[string]any) error {
	var (
		b    []byte
		mode = os.FileMode(0o600)
		err  error
	)
	if strings.EqualFold(filepath.Ext(c.path), ".json") {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		if err = enc.Encode(d); err != nil {
			return err
		}
		b = []byte(buf.String())
		mode = 0o644
	} else {
		if b, err = yaml.Marshal(d); err != nil {
			return err
		}
	}
	return atomicWriteFile(c.path, b, mode)
}

func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".mma-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("atomic rename %s: %w", path, err)
	}
	return nil
}

// update applies fn to the config map under the lock and saves the result.
func (c *configStore) update(fn func(d map[string]any) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.loadLocked()
	if err := fn(d); err != nil {
		return err
	}
	return c.saveLocked(d)
}

// ---- Python-like helpers for untyped JSON maps ----

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// pyTruthy approximates Python truthiness for JSON-decoded values.
func pyTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

func pyStr(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	}
	return ""
}

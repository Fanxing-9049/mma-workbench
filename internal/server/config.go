package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Config mirrors all MMA_* environment variables of the original Python server.
type Config struct {
	Version         string
	Port            int
	Host            string
	AppDir          string
	DataDir         string
	ConfigFile      string
	ProgressFile    string
	MdcDB           string
	MdcAPI          string
	ActorPhotos     string
	MdcConfig       string
	PathMap         []PathMapEntry
	Disks           []DiskEntry
	EmbyURL         string
	EmbyDB          string
	EmbyAuthDB      string
	PsDB            string
	EmbyMediaPrefix string
	EmbyMediaHost   string
	ProxyAllow      map[string]bool
	NoEmby          bool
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

// DefaultConfig builds the configuration from environment variables (same names/defaults as Python).
func DefaultConfig() Config {
	appDir, err := os.Executable()
	if err != nil {
		appDir = "."
	} else {
		appDir = filepath.Dir(appDir)
	}
	dataDir := envOr("MMA_DATA_DIR", filepath.Join(appDir, "data"))
	cfg := Config{
		Version:         "1.0.0-go",
		Port:            envIntOr("MMA_PORT", 9212),
		Host:            envOr("MMA_HOST", "0.0.0.0"),
		AppDir:          appDir,
		DataDir:         dataDir,
		ConfigFile:      envOr("MMA_CONFIG", filepath.Join(dataDir, "mma_config.json")),
		ProgressFile:    envOr("MMA_PROGRESS", filepath.Join(dataDir, "progress.json")),
		MdcDB:           envOr("MMA_MDC_DB", "/vol1/1000/app/mdc/data/mdc_ng.db"),
		MdcAPI:          envOr("MMA_MDC_API", "http://172.21.0.2:9207"),
		ActorPhotos:     envOr("MMA_ACTOR_PHOTOS", "/vol1/1000/app/mdc/data/actor_photos"),
		MdcConfig:       envOr("MMA_MDC_CONFIG", "/vol1/1000/app/mdc/config.json"),
		EmbyURL:         envOr("MMA_EMBY_URL", "http://127.0.0.1:8096"),
		EmbyDB:          envOr("MMA_EMBY_DB", "/vol1/1000/app/emby1/config/data/library.db"),
		EmbyAuthDB:      envOr("MMA_EMBY_AUTH_DB", "/vol1/1000/app/emby1/config/data/authentication.db"),
		PsDB:            envOr("MMA_PS_DB", "/vol1/1000/app/ps2115/data/ps2115.db"),
		EmbyMediaPrefix: envOr("MMA_EMBY_MEDIA_PREFIX", "/Media/115/"),
		EmbyMediaHost:   envOr("MMA_EMBY_MEDIA_HOST", "/vol1/1000/媒体库/115/"),
		ProxyAllow:      map[string]bool{},
		NoEmby:          os.Getenv("MMA_NO_EMBY") == "1",
	}
	rawMap := envOr("MMA_PATH_MAP", "/av1/=/vol1/1000/媒体库/115/;/av/=/vol1/1000/CloudDrive/;/av2/=/vol02/1000-1-0c01a4a6/")
	for _, kv := range parseKVPairs(rawMap, ";") {
		c, h := kv.Name, kv.Host
		if !strings.HasSuffix(c, "/") {
			c += "/"
		}
		if !strings.HasSuffix(h, "/") {
			h += "/"
		}
		cfg.PathMap = append(cfg.PathMap, PathMapEntry{Container: c, Host: h})
	}
	rawDisks := envOr("MMA_DISKS", "115 媒体库=/vol1/1000/媒体库/115;MDC 数据=/vol1/1000/app/mdc")
	for _, kv := range parseKVPairs(rawDisks, ";") {
		cfg.Disks = append(cfg.Disks, DiskEntry{Name: kv.Name, Host: kv.Host})
	}
	if raw := envOr("MMA_PROXY_ALLOW", ""); raw != "" {
		for _, h := range strings.Split(raw, ",") {
			if h = strings.TrimSpace(h); h != "" {
				cfg.ProxyAllow[h] = true
			}
		}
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
	if err := json.Unmarshal(b, &d); err != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func (c *configStore) save(d map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveLocked(d)
}

func (c *configStore) saveLocked(d map[string]any) error {
	if dir := filepath.Dir(c.path); dir != "" && dir != "." {
		os.MkdirAll(dir, 0o755)
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(d); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(buf.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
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

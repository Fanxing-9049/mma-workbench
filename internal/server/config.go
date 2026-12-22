package server

import (
	"mma/internal/config"
	"mma/internal/store"
)

// Config mirrors the resolved runtime configuration used by the server.
type Config = config.Config

// PathMapEntry maps a container/display path prefix to a host path prefix.
type PathMapEntry = config.PathMapEntry

// DiskEntry is a named storage root reported by /api/config and /api/overview.
type DiskEntry = config.DiskEntry

// Library is one configured media library.
type Library struct {
	Name     string `json:"name"`
	Source   string `json:"source"`
	Path     string `json:"path"`
	HomeRail bool   `json:"home_rail"`
	EmbyPage bool   `json:"emby_page"`
}

// DefaultConfig builds the runtime config from sanitized defaults plus env overrides.
var DefaultConfig = config.DefaultConfig

// LoadConfig loads YAML configuration (explicit --config, MMA_CONFIG, or search path).
func LoadConfig(path string) (Config, error) { return config.LoadConfig(path) }

func configToServer(f config.File, cfgPath, appDir string) Config {
	return config.ConfigToServer(f, cfgPath, appDir)
}

// ---- Python-like helpers for untyped JSON maps ----

func pyTruthy(v any) bool { return store.PyTruthy(v) }

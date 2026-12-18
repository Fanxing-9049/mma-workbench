package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// 系统集成配置（Emby / MDC / PS2115 / 路径映射 / 磁盘），与用户媒体库配置分开存放。
// 用户配置文件（mma_config_v3.json）只保留 libraries（媒体库路径）。
var (
	sysCfgMu   sync.Mutex
	sysApplyMu sync.Mutex
	sysCfg     = map[string]any{}
)

func sysCfgPath() string {
	return envOr("MMA_SYSTEM_CONFIG", filepath.Join(DataDir, "mma_system.json"))
}

func buildPathMap(s string) [][2]string {
	out := [][2]string{}
	for _, kv := range parseKVPairs(s, ";") {
		a, b := kv[0], kv[1]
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

func applySystemConfig(m map[string]any) {
	sysApplyMu.Lock()
	defer sysApplyMu.Unlock()
	setS := func(k string, dst *string) {
		if v := strings.TrimSpace(str(m[k])); v != "" {
			*dst = v
		}
	}
	if v := strings.TrimSpace(str(m["emby_url"])); v != "" {
		EmbyURL = strings.TrimRight(v, "/")
	}
	setS("emby_db", &EmbyDB)
	setS("emby_auth_db", &AuthDB)
	setS("emby_media_prefix", &EmbyMediaPrefix)
	if v := strings.TrimSpace(str(m["emby_media_host"])); v != "" {
		EmbyMediaHost = v
		if !strings.HasSuffix(EmbyMediaHost, "/") {
			EmbyMediaHost += "/"
		}
	}
	if v := strings.TrimSpace(str(m["mdc_api"])); v != "" {
		MDCApi = strings.TrimRight(v, "/")
	}
	setS("mdc_db", &DBFile)
	setS("mdc_config", &ConfigJSON)
	setS("actor_photos", &ActorPhotos)
	if v := strings.TrimSpace(str(m["ps_url"])); v != "" {
		PSURL = strings.TrimRight(v, "/")
	}
	setS("ps_db", &PSDB)
	setS("ps_config", &PSConfig)
	if v := strings.TrimSpace(str(m["path_map"])); v != "" {
		PathMap = buildPathMap(v)
	}
	if v := strings.TrimSpace(str(m["disks"])); v != "" {
		Disks = parseKVPairs(v, ";")
	}
}

func loadSystemConfig() {
	if configIsYAML {
		return
	}
	b, err := os.ReadFile(sysCfgPath())
	if err != nil {
		return
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return
	}
	sysCfgMu.Lock()
	sysCfg = m
	sysCfgMu.Unlock()
	applySystemConfig(m)
}

func sysCfgSnapshot() map[string]any {
	sysCfgMu.Lock()
	defer sysCfgMu.Unlock()
	out := map[string]any{}
	for k, v := range sysCfg {
		out[k] = v
	}
	return out
}

func sysCfgFeatureMDC() (bool, bool) {
	sysCfgMu.Lock()
	defer sysCfgMu.Unlock()
	if f, ok := sysCfg["features"].(map[string]any); ok {
		if b, ok := f["mdc"].(bool); ok {
			return b, true
		}
	}
	return false, false
}

var libCardFieldOrder = []string{"num", "title", "date"}

func normalizeLibCardFields(s string) string {
	seen := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "num" || p == "title" || p == "date" {
			seen[p] = true
		}
	}
	out := []string{}
	for _, k := range libCardFieldOrder {
		if seen[k] {
			out = append(out, k)
		}
	}
	return strings.Join(out, ",")
}

// libCardFieldsString 返回前台媒体库卡片显示的字段；未配置时默认全开。
func libCardFieldsString() string {
	sysCfgMu.Lock()
	defer sysCfgMu.Unlock()
	v, ok := sysCfg["lib_card_fields"]
	if !ok {
		return "num,title,date"
	}
	return normalizeLibCardFields(str(v))
}

func setSysCfgFeatureMDC(v any) error {
	sysCfgMu.Lock()
	defer sysCfgMu.Unlock()
	feats, _ := sysCfg["features"].(map[string]any)
	if feats == nil {
		feats = map[string]any{}
	}
	switch x := v.(type) {
	case nil:
		delete(feats, "mdc")
	case bool:
		feats["mdc"] = x
	}
	if len(feats) > 0 {
		sysCfg["features"] = feats
	} else {
		delete(sysCfg, "features")
	}
	return writeSysCfgLocked()
}

func writeSysCfgLocked() error {
	if configIsYAML {
		configMu.Lock()
		defer configMu.Unlock()
		syncAppCfgFromSysCfgLocked()
		return saveAppConfigLocked()
	}
	b, err := json.MarshalIndent(sysCfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(sysCfgPath(), b)
}

func systemConfigPayload() map[string]any {
	m := sysCfgSnapshot()
	out := map[string]any{
		"emby_url":           EmbyURL,
		"emby_db":            EmbyDB,
		"emby_auth_db":       AuthDB,
		"emby_media_prefix":  EmbyMediaPrefix,
		"emby_media_host":    EmbyMediaHost,
		"mdc_api":            MDCApi,
		"mdc_db":             DBFile,
		"mdc_config":         ConfigJSON,
		"actor_photos":       ActorPhotos,
		"ps_url":             PSURL,
		"ps_db":              PSDB,
		"ps_config":          PSConfig,
		"smb_user":           str(m["smb_user"]),
		"smb_domain":         str(m["smb_domain"]),
		"smb_pass_set":       str(m["smb_pass"]) != "",
		"notify_enabled":     str(m["notify_enabled"]),
		"tg_token_set":       str(m["tg_token"]) != "",
		"tg_chat_id":         str(m["tg_chat_id"]),
		"tg_proxy":           str(m["tg_proxy"]),
		"tg_api_base":        str(m["tg_api_base"]),
		"notify_send_poster": str(m["notify_send_poster"]),
		"notify_new_item":    str(m["notify_new_item"]),
		"notify_new_episode": str(m["notify_new_episode"]),
		"lib_card_fields":    libCardFieldsString(),
	}
	if b, ok := catalogWatchSetting(); ok {
		if b {
			out["catalog_watch"] = "1"
		} else {
			out["catalog_watch"] = "0"
		}
	} else {
		out["catalog_watch"] = ""
	}
	pm := []string{}
	for _, x := range PathMap {
		pm = append(pm, x[0]+"="+strings.TrimRight(x[1], "/"))
	}
	dk := []string{}
	for _, x := range Disks {
		dk = append(dk, x[0]+"="+x[1])
	}
	out["path_map"] = strings.Join(pm, ";")
	out["disks"] = strings.Join(dk, ";")
	if f, ok := m["features"]; ok {
		out["features"] = f
	}
	cfgFile := AppConfigPath
	if cfgFile == "" {
		cfgFile = sysCfgPath()
	}
	out["config_file"] = cfgFile
	return out
}

func handleSystemConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		sendJSON(w, 200, systemConfigPayload())
		return
	}
	if r.Method != http.MethodPost {
		sendErr(w, 405, "method not allowed")
		return
	}
	var req map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	sysCfgMu.Lock()
	watchChanged := false
	for _, k := range []string{"emby_url", "emby_db", "emby_auth_db", "emby_media_prefix", "emby_media_host",
		"mdc_api", "mdc_db", "mdc_config", "actor_photos", "mdc_scrape_prefix", "mdc_media_prefix", "ps_url", "ps_db", "ps_config", "path_map", "disks", "smb_user", "smb_pass", "smb_domain",
		"notify_enabled", "tg_token", "tg_chat_id", "tg_proxy", "tg_api_base", "notify_send_poster", "notify_new_item", "notify_new_episode", "lib_card_fields", "catalog_watch"} {
		if v, ok := req[k]; ok {
			val := strings.TrimSpace(str(v))
			if k == "tg_token" && val == "" {
				continue // 留空表示不修改已保存的 Token
			}
			if k == "lib_card_fields" {
				val = normalizeLibCardFields(val)
			}
			if k == "catalog_watch" {
				switch strings.ToLower(val) {
				case "1", "true", "on", "yes":
					val = "1"
				default:
					val = "0"
				}
				watchChanged = true
			}
			sysCfg[k] = val
		}
	}
	applySystemConfig(sysCfg)
	err := writeSysCfgLocked()
	sysCfgMu.Unlock()
	if err != nil {
		sendErr(w, 500, "write system config failed: "+err.Error())
		return
	}
	invalidateCaches()
	mdcDirsCache.Lock()
	mdcDirsCache.v = nil
	mdcDirsCache.Unlock()
	homeMdcCache.Lock()
	homeMdcCache.v = nil
	homeMdcCache.Unlock()
	resolveFeatures()
	if watchChanged {
		catalogApplyWatchSetting()
	}
	if !catalogOn {
		go loadEmbyPaths()
	}
	sendJSON(w, 200, systemConfigPayload())
}

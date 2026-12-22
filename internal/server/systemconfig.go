package server

import (
	"encoding/json"
	"fmt"
	"mma/internal/config"
	"mma/internal/store"
	"net/http"
	"net/url"
	"strings"
)

// sysCfgSnapshot returns the persisted "system" section of mma.yaml.
func (s *Server) sysCfgSnapshot() map[string]any {
	d := s.cfgStore.Load()
	m := store.AsMap(d["system"])
	if m == nil {
		return map[string]any{}
	}
	return m
}

func (s *Server) applySystemMap(m map[string]any) {
	if v := strings.TrimSpace(store.PyStr(m["emby_url"])); v != "" {
		s.cfg.EmbyURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_db"])); v != "" {
		s.cfg.EmbyDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_auth_db"])); v != "" {
		s.cfg.EmbyAuthDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_media_prefix"])); v != "" {
		s.cfg.EmbyMediaPrefix = v
	}
	if v := strings.TrimSpace(store.PyStr(m["emby_media_host"])); v != "" {
		s.cfg.EmbyMediaHost = v
		if !strings.HasSuffix(s.cfg.EmbyMediaHost, "/") {
			s.cfg.EmbyMediaHost += "/"
		}
	}
	if v := strings.TrimSpace(store.PyStr(m["mdc_api"])); v != "" {
		s.cfg.MdcAPI = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(store.PyStr(m["mdc_db"])); v != "" {
		s.cfg.MdcDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["mdc_config"])); v != "" {
		s.cfg.MdcConfig = v
	}
	if v := strings.TrimSpace(store.PyStr(m["actor_photos"])); v != "" {
		s.cfg.ActorPhotos = v
	}
	if v := strings.TrimSpace(store.PyStr(m["ps_db"])); v != "" {
		s.cfg.PsDB = v
	}
	if v := strings.TrimSpace(store.PyStr(m["path_map"])); v != "" {
		pm := []PathMapEntry{}
		for _, e := range config.ParseKVPairs(v, ";") {
			pm = append(pm, PathMapEntry{Container: e.Name, Host: e.Host})
		}
		s.cfg.PathMap = pm
	}
	if v := strings.TrimSpace(store.PyStr(m["disks"])); v != "" {
		s.cfg.Disks = config.ParseKVPairs(v, ";")
	}
}

func (s *Server) systemConfigPayload() map[string]any {
	m := s.sysCfgSnapshot()
	pm := []string{}
	for _, x := range s.cfg.PathMap {
		pm = append(pm, x.Container+"="+strings.TrimRight(x.Host, "/"))
	}
	dk := []string{}
	for _, x := range s.cfg.Disks {
		dk = append(dk, x.Name+"="+x.Host)
	}
	watch := ""
	if st := s.catalogWatchStatus(); st != nil {
		if b, ok := st["enabled"].(bool); ok {
			if b {
				watch = "1"
			} else {
				watch = "0"
			}
		}
	}
	out := map[string]any{
		"emby_url":                  s.cfg.EmbyURL,
		"emby_db":                   s.cfg.EmbyDB,
		"emby_auth_db":              s.cfg.EmbyAuthDB,
		"emby_media_prefix":         s.cfg.EmbyMediaPrefix,
		"emby_media_host":           s.cfg.EmbyMediaHost,
		"mdc_api":                   s.cfg.MdcAPI,
		"mdc_db":                    s.cfg.MdcDB,
		"mdc_config":                s.cfg.MdcConfig,
		"actor_photos":              s.cfg.ActorPhotos,
		"ps_db":                     s.cfg.PsDB,
		"path_map":                  strings.Join(pm, ";"),
		"disks":                     strings.Join(dk, ";"),
		"notify_enabled":            store.PyStr(m["notify_enabled"]),
		"tg_token_set":              store.PyStr(m["tg_token"]) != "",
		"tg_chat_id":                store.PyStr(m["tg_chat_id"]),
		"tg_proxy":                  store.PyStr(m["tg_proxy"]),
		"tg_api_base":               store.PyStr(m["tg_api_base"]),
		"notify_send_poster":        store.PyStr(m["notify_send_poster"]),
		"notify_new_item":           store.PyStr(m["notify_new_item"]),
		"notify_new_episode":        store.PyStr(m["notify_new_episode"]),
		"lib_card_fields":           store.PyStr(m["lib_card_fields"]),
		"catalog_watch":             watch,
		"webhook_enabled":           store.PyStr(m["webhook_enabled"]),
		"webhook_allow_private":     store.PyStr(m["webhook_allow_private"]),
		"webhook_endpoints":         s.webhookEndpointsForPayload(),
		"webhook_inbound_token_set": store.PyStr(m["webhook_inbound_token"]) != "",
		"webhook_silence_sec":       store.PyStr(m["webhook_silence_sec"]),
		"config_file":               s.cfg.ConfigFile,
	}
	if f, ok := m["features"]; ok {
		out["features"] = f
	}
	return out
}

func (s *Server) handleSystemConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		// Internal paths, DB locations and TG settings are only for users that
		// may change system settings; other viewers get an empty payload.
		if u := currentAuthUser(r); u != nil && !u.Can(permSystemSettings) {
			writeJSON(w, 200, map[string]any{"restricted": true})
			return
		}
		writeJSON(w, 200, s.systemConfigPayload())
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	watchChanged := false
	var watchVal bool
	whEndpointsSet := false
	whEndpointsJSON := ""
	if raw, present := req["webhook_endpoints"]; present {
		incoming := parseWebhookEndpoints(raw)
		for _, ep := range incoming {
			pu, perr := url.Parse(ep.URL)
			if perr != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Hostname() == "" {
				writeErr(w, 400, "Webhook URL 无效: "+ep.URL)
				return
			}
		}
		old := parseWebhookEndpoints(s.sysCfgSnapshot()["webhook_endpoints"])
		incoming = mergeWebhookSecrets(incoming, old)
		if b, merr := json.Marshal(incoming); merr == nil {
			whEndpointsJSON = string(b)
			whEndpointsSet = true
		}
	}
	changedKeys := []string{}
	err := s.cfgStore.Update(func(d map[string]any) error {
		sys := store.AsMap(d["system"])
		if sys == nil {
			sys = map[string]any{}
		}
		for _, k := range []string{"emby_url", "emby_db", "emby_auth_db", "emby_media_prefix", "emby_media_host",
			"mdc_api", "mdc_db", "mdc_config", "actor_photos", "mdc_scrape_prefix", "mdc_media_prefix", "ps_db",
			"path_map", "disks", "smb_user", "smb_pass", "smb_domain",
			"notify_enabled", "tg_token", "tg_chat_id", "tg_proxy", "tg_api_base", "notify_send_poster", "notify_new_item", "notify_new_episode", "lib_card_fields", "catalog_watch",
			"webhook_enabled", "webhook_allow_private", "webhook_inbound_token", "webhook_silence_sec"} {
			v, present := req[k]
			if !present {
				continue
			}
			val := strings.TrimSpace(store.PyStr(v))
			if (k == "tg_token" || k == "webhook_inbound_token") && val == "" {
				continue
			}
			if k == "catalog_watch" {
				switch strings.ToLower(val) {
				case "1", "true", "on", "yes":
					watchVal, val = true, "1"
				default:
					watchVal, val = false, "0"
				}
				watchChanged = true
			}
			sys[k] = val
			changedKeys = append(changedKeys, k)
		}
		if v, ok := req["webhook_inbound_token_clear"]; ok {
			switch strings.ToLower(strings.TrimSpace(store.PyStr(v))) {
			case "1", "true", "on", "yes":
				delete(sys, "webhook_inbound_token")
				changedKeys = append(changedKeys, "webhook_inbound_token")
			}
		}
		if whEndpointsSet {
			sys["webhook_endpoints"] = whEndpointsJSON
			changedKeys = append(changedKeys, "webhook_endpoints")
		}
		d["system"] = sys
		return nil
	})
	if err != nil {
		writeErr(w, 500, "write system config failed: "+err.Error())
		return
	}
	s.applySystemMap(s.sysCfgSnapshot())
	s.homeCachesClear()
	if len(changedKeys) > 0 {
		s.emit("info", "config", "config.changed", "系统设置已更新: "+strings.Join(changedKeys, ", "), map[string]any{"keys": changedKeys})
	}
	if watchChanged {
		_ = s.setCatalogWatchSetting(watchVal)
		if c := s.ensureCatalog(); c != nil && c.enabled && c.db != nil {
			c.setWatchEnabled(watchVal)
		}
	}
	writeJSON(w, 200, s.systemConfigPayload())
}

func (s *Server) handleLibsReorder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	arr, ok := req["names"].([]any)
	if !ok {
		writeErr(w, 400, "bad names")
		return
	}
	cur := s.getLibraries()
	byName := map[string]Library{}
	for _, l := range cur {
		byName[l.Name] = l
	}
	if len(arr) != len(cur) {
		writeErr(w, 400, "names 必须包含全部媒体库")
		return
	}
	out := make([]Library, 0, len(cur))
	seen := map[string]bool{}
	for _, x := range arr {
		nm := store.PyStr(x)
		l, ok := byName[nm]
		if !ok {
			writeErr(w, 400, "未知媒体库: "+nm)
			return
		}
		if seen[nm] {
			writeErr(w, 400, "重复媒体库: "+nm)
			return
		}
		seen[nm] = true
		out = append(out, l)
	}
	if !s.saveLibraries(out) {
		writeErr(w, 500, "write config failed")
		return
	}
	writeJSON(w, 200, map[string]any{"libraries": s.getLibraries()})
}

func (s *Server) handleMdcJob(w http.ResponseWriter, r *http.Request) {
	jid := firstOr(r.URL.Query(), "id", "")
	if !digitIDRe.MatchString(jid) {
		writeErr(w, 400, "bad id")
		return
	}
	code, text := s.mdcCall("GET", "/api/manual-jobs/"+jid, nil)
	var d map[string]any
	if json.Unmarshal([]byte(text), &d) != nil {
		writeErr(w, 502, fmt.Sprintf("MDC 返回 %d", code))
		return
	}
	writeJSON(w, 200, d)
}

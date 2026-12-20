package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// sysCfgSnapshot returns the persisted "system" section of mma.yaml.
func (s *Server) sysCfgSnapshot() map[string]any {
	d := s.cfgStore.load()
	m := asMap(d["system"])
	if m == nil {
		return map[string]any{}
	}
	return m
}

func (s *Server) applySystemMap(m map[string]any) {
	if v := strings.TrimSpace(pyStr(m["emby_url"])); v != "" {
		s.cfg.EmbyURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(pyStr(m["emby_db"])); v != "" {
		s.cfg.EmbyDB = v
	}
	if v := strings.TrimSpace(pyStr(m["emby_auth_db"])); v != "" {
		s.cfg.EmbyAuthDB = v
	}
	if v := strings.TrimSpace(pyStr(m["emby_media_prefix"])); v != "" {
		s.cfg.EmbyMediaPrefix = v
	}
	if v := strings.TrimSpace(pyStr(m["emby_media_host"])); v != "" {
		s.cfg.EmbyMediaHost = v
		if !strings.HasSuffix(s.cfg.EmbyMediaHost, "/") {
			s.cfg.EmbyMediaHost += "/"
		}
	}
	if v := strings.TrimSpace(pyStr(m["mdc_api"])); v != "" {
		s.cfg.MdcAPI = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(pyStr(m["mdc_db"])); v != "" {
		s.cfg.MdcDB = v
	}
	if v := strings.TrimSpace(pyStr(m["mdc_config"])); v != "" {
		s.cfg.MdcConfig = v
	}
	if v := strings.TrimSpace(pyStr(m["actor_photos"])); v != "" {
		s.cfg.ActorPhotos = v
	}
	if v := strings.TrimSpace(pyStr(m["ps_db"])); v != "" {
		s.cfg.PsDB = v
	}
	if v := strings.TrimSpace(pyStr(m["path_map"])); v != "" {
		pm := []PathMapEntry{}
		for _, e := range parseKVPairs(v, ";") {
			pm = append(pm, PathMapEntry{Container: e.Name, Host: e.Host})
		}
		s.cfg.PathMap = pm
	}
	if v := strings.TrimSpace(pyStr(m["disks"])); v != "" {
		s.cfg.Disks = parseKVPairs(v, ";")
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
		"emby_url":           s.cfg.EmbyURL,
		"emby_db":            s.cfg.EmbyDB,
		"emby_auth_db":       s.cfg.EmbyAuthDB,
		"emby_media_prefix":  s.cfg.EmbyMediaPrefix,
		"emby_media_host":    s.cfg.EmbyMediaHost,
		"mdc_api":            s.cfg.MdcAPI,
		"mdc_db":             s.cfg.MdcDB,
		"mdc_config":         s.cfg.MdcConfig,
		"actor_photos":       s.cfg.ActorPhotos,
		"ps_db":              s.cfg.PsDB,
		"path_map":           strings.Join(pm, ";"),
		"disks":              strings.Join(dk, ";"),
		"notify_enabled":     pyStr(m["notify_enabled"]),
		"tg_token_set":       pyStr(m["tg_token"]) != "",
		"tg_chat_id":         pyStr(m["tg_chat_id"]),
		"tg_proxy":           pyStr(m["tg_proxy"]),
		"tg_api_base":        pyStr(m["tg_api_base"]),
		"notify_send_poster": pyStr(m["notify_send_poster"]),
		"notify_new_item":    pyStr(m["notify_new_item"]),
		"notify_new_episode": pyStr(m["notify_new_episode"]),
		"lib_card_fields":    pyStr(m["lib_card_fields"]),
		"catalog_watch":      watch,
		"webhook_enabled":    pyStr(m["webhook_enabled"]),
		"webhook_allow_private": pyStr(m["webhook_allow_private"]),
		"webhook_endpoints":  s.webhookEndpointsForPayload(),
		"webhook_inbound_token_set": pyStr(m["webhook_inbound_token"]) != "",
		"webhook_silence_sec":       pyStr(m["webhook_silence_sec"]),
		"config_file":        s.cfg.ConfigFile,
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
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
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
				writeJSON(w, 400, map[string]any{"error": "Webhook URL 无效: " + ep.URL})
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
	err := s.cfgStore.update(func(d map[string]any) error {
		sys := asMap(d["system"])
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
			val := strings.TrimSpace(pyStr(v))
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
			switch strings.ToLower(strings.TrimSpace(pyStr(v))) {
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
		writeJSON(w, 500, map[string]any{"error": "write system config failed: " + err.Error()})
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
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad request"})
		return
	}
	arr, ok := req["names"].([]any)
	if !ok {
		writeJSON(w, 400, map[string]any{"error": "bad names"})
		return
	}
	cur := s.getLibraries()
	byName := map[string]Library{}
	for _, l := range cur {
		byName[l.Name] = l
	}
	if len(arr) != len(cur) {
		writeJSON(w, 400, map[string]any{"error": "names 必须包含全部媒体库"})
		return
	}
	out := make([]Library, 0, len(cur))
	seen := map[string]bool{}
	for _, x := range arr {
		nm := pyStr(x)
		l, ok := byName[nm]
		if !ok {
			writeJSON(w, 400, map[string]any{"error": "未知媒体库: " + nm})
			return
		}
		if seen[nm] {
			writeJSON(w, 400, map[string]any{"error": "重复媒体库: " + nm})
			return
		}
		seen[nm] = true
		out = append(out, l)
	}
	if !s.saveLibraries(out) {
		writeJSON(w, 500, map[string]any{"error": "write config failed"})
		return
	}
	writeJSON(w, 200, map[string]any{"libraries": s.getLibraries()})
}

func (s *Server) handleMdcJob(w http.ResponseWriter, r *http.Request) {
	jid := firstOr(r.URL.Query(), "id", "")
	if !digitIDRe.MatchString(jid) {
		writeJSON(w, 400, map[string]any{"error": "bad id"})
		return
	}
	code, text := s.mdcCall("GET", "/api/manual-jobs/"+jid, nil)
	var d map[string]any
	if json.Unmarshal([]byte(text), &d) != nil {
		writeJSON(w, 502, map[string]any{"error": fmt.Sprintf("MDC 返回 %d", code)})
		return
	}
	writeJSON(w, 200, d)
}

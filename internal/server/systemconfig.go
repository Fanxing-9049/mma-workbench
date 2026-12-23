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
func (s *Server) sysCfgSnapshot() map[string]any { return config.SysSnapshot(s.cfgStore) }

func (s *Server) applySystemMap(m map[string]any) {
	s.cfgMu.Lock()
	config.ApplySystemMap(&s.cfg, m)
	s.cfgMu.Unlock()
}

func (s *Server) systemConfigPayload() map[string]any {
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
	return s.cfgSnap().SystemPayload(s.cfgStore, watch, s.webhookEndpointsForPayload())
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
	upd, err := config.UpdateSystem(s.cfgStore, req, whEndpointsJSON, whEndpointsSet)
	changedKeys := upd.Keys
	watchChanged, watchVal := upd.WatchChanged, upd.WatchVal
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

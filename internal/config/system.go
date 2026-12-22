package config

import (
	"mma/internal/store"
	"strings"
)

// SystemKeys lists the persisted "system" keys accepted from the settings UI.
var SystemKeys = []string{"emby_url", "emby_db", "emby_auth_db", "emby_media_prefix", "emby_media_host",
	"mdc_api", "mdc_db", "mdc_config", "actor_photos", "mdc_scrape_prefix", "mdc_media_prefix", "ps_db",
	"path_map", "disks", "smb_user", "smb_pass", "smb_domain",
	"notify_enabled", "tg_token", "tg_chat_id", "tg_proxy", "tg_api_base", "notify_send_poster", "notify_new_item", "notify_new_episode", "lib_card_fields", "catalog_watch",
	"webhook_enabled", "webhook_allow_private", "webhook_inbound_token", "webhook_silence_sec"}

// SysSnapshot returns the persisted "system" section of mma.yaml.
func SysSnapshot(st *Store) map[string]any {
	var d map[string]any
	if st != nil {
		d = st.Load()
	}
	m := store.AsMap(d["system"])
	if m == nil {
		return map[string]any{}
	}
	return m
}

// SystemPayload builds the GET /api/system/config response body.
func (c Config) SystemPayload(st *Store, watch string, webhookEndpoints any) map[string]any {
	m := SysSnapshot(st)
	pm := []string{}
	for _, x := range c.PathMap {
		pm = append(pm, x.Container+"="+strings.TrimRight(x.Host, "/"))
	}
	dk := []string{}
	for _, x := range c.Disks {
		dk = append(dk, x.Name+"="+x.Host)
	}
	out := map[string]any{
		"emby_url":                  c.EmbyURL,
		"emby_db":                   c.EmbyDB,
		"emby_auth_db":              c.EmbyAuthDB,
		"emby_media_prefix":         c.EmbyMediaPrefix,
		"emby_media_host":           c.EmbyMediaHost,
		"mdc_api":                   c.MdcAPI,
		"mdc_db":                    c.MdcDB,
		"mdc_config":                c.MdcConfig,
		"actor_photos":              c.ActorPhotos,
		"ps_db":                     c.PsDB,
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
		"webhook_endpoints":         webhookEndpoints,
		"webhook_inbound_token_set": store.PyStr(m["webhook_inbound_token"]) != "",
		"webhook_silence_sec":       store.PyStr(m["webhook_silence_sec"]),
		"config_file":               c.ConfigFile,
	}
	if f, ok := m["features"]; ok {
		out["features"] = f
	}
	return out
}

// SystemUpdateResult reports what UpdateSystem changed.
type SystemUpdateResult struct {
	Keys         []string
	WatchChanged bool
	WatchVal     bool
}

// UpdateSystem merges the POSTed settings into the persisted "system" section.
// endpointsJSON/endpointsSet carry the already validated/merged webhook list.
func UpdateSystem(st *Store, req map[string]any, endpointsJSON string, endpointsSet bool) (SystemUpdateResult, error) {
	res := SystemUpdateResult{Keys: []string{}}
	if st == nil {
		return res, nil
	}
	err := st.Update(func(d map[string]any) error {
		sys := store.AsMap(d["system"])
		if sys == nil {
			sys = map[string]any{}
		}
		for _, k := range SystemKeys {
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
					res.WatchVal, val = true, "1"
				default:
					res.WatchVal, val = false, "0"
				}
				res.WatchChanged = true
			}
			sys[k] = val
			res.Keys = append(res.Keys, k)
		}
		if v, ok := req["webhook_inbound_token_clear"]; ok {
			switch strings.ToLower(strings.TrimSpace(store.PyStr(v))) {
			case "1", "true", "on", "yes":
				delete(sys, "webhook_inbound_token")
				res.Keys = append(res.Keys, "webhook_inbound_token")
			}
		}
		if endpointsSet {
			sys["webhook_endpoints"] = endpointsJSON
			res.Keys = append(res.Keys, "webhook_endpoints")
		}
		d["system"] = sys
		return nil
	})
	return res, err
}

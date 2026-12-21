package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

func (s *Server) handleLibsPost(w http.ResponseWriter, r *http.Request) {
	oldLibs := s.getLibraries()
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	raw, exists := req["libraries"]
	if !exists {
		writeErr(w, 400, "missing libraries")
		return
	}
	arr, ok := raw.([]any)
	if !ok {
		writeErr(w, 400, "bad libraries")
		return
	}
	out := []Library{}
	seen := map[string]bool{}
	for _, x := range arr {
		c, ok := s.cleanLib(x)
		if !ok {
			nm, src := "", ""
			if m := asMap(x); m != nil {
				nm, src = pyStr(m["name"]), pyStr(m["source"])
			} else {
				nm = pyStr(x)
			}
			hint := ""
			if src == "emby" {
				hint = "（Emby 库路径必须在 115 媒体库 /Media/115/ 下）"
			}
			writeErr(w, 400, "无效媒体库: "+nm+hint)
			return
		}
		if seen[c.Name] {
			writeErr(w, 400, "duplicate name: "+c.Name)
			return
		}
		if c.Source != "emby" {
			rp := s.resolveHostPath(c.Path)
			if !dirExists(rp) {
				writeErr(w, 400, "路径不存在: "+rp)
				return
			}
		}
		seen[c.Name] = true
		out = append(out, c)
	}
	if !s.saveLibraries(out) {
		writeErr(w, 500, "write config failed")
		return
	}
	s.embyOVMu.Lock()
	s.embyOVSet = false
	s.embyOVMu.Unlock()
	s.homeLatestMu.Lock()
	s.homeLatestV = nil
	s.homeLatestMu.Unlock()
	s.homeLibMu.Lock()
	s.homeLib = map[string]*homeLibCache{}
	s.homeLibMu.Unlock()
	s.clearLibScan()
	if c := s.cat; c != nil && c.enabled && c.db != nil {
		oldBy := map[string]Library{}
		for _, l := range oldLibs {
			oldBy[l.Name] = l
		}
		changed := []string{}
		for _, l := range out {
			if o, ok := oldBy[l.Name]; !ok || o.Path != l.Path || o.Source != l.Source {
				changed = append(changed, l.Name)
			}
		}
		c.invalidateItemsCache()
		if len(changed) > 0 {
			c.rescanLibs(false, changed)
		} else {
			go func() {
				_ = c.syncLibraries()
				c.recomputeStats()
				c.ftsEnsure()
			}()
		}
		c.refreshWatch()
	}
	writeJSON(w, 200, s.libsState())
}

func (s *Server) handleFeaturesPost(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	if v, present := req["mdc"]; present {
		err := s.cfgStore.update(func(cfg map[string]any) error {
			feats := asMap(cfg["features"])
			if feats == nil {
				feats = map[string]any{}
			}
			if v == nil || v == "auto" {
				delete(feats, "mdc")
			} else if b, isBool := v.(bool); isBool {
				feats["mdc"] = b
			} else {
				return errBadMdc
			}
			if len(feats) > 0 {
				cfg["features"] = feats
			} else {
				delete(cfg, "features")
			}
			return nil
		})
		if errors.Is(err, errBadMdc) {
			writeErr(w, 400, "bad mdc value")
			return
		}
		if err != nil {
			writeErr(w, 500, "write config failed")
			return
		}
	}
	writeJSON(w, 200, s.resolveFeatures())
}

func parseIDList(req map[string]any) ([]int64, bool) {
	raw, ok := req["ids"]
	if !ok || raw == nil {
		if idv, has := req["id"]; has && idv != nil {
			raw = []any{idv}
		} else {
			raw = []any{}
		}
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(arr) > 200 {
		arr = arr[:200]
	}
	ids := make([]int64, 0, len(arr))
	for _, x := range arr {
		switch t := x.(type) {
		case float64:
			ids = append(ids, int64(t))
		case string:
			n, err := strconv.ParseInt(t, 10, 64)
			if err != nil {
				return nil, false
			}
			ids = append(ids, n)
		default:
			return nil, false
		}
	}
	return ids, true
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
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
	act := pyStr(req["action"])
	ids, ok := parseIDList(req)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	if len(ids) == 0 {
		writeErr(w, 400, "no ids")
		return
	}
	switch act {
	case "delete":
		out := []map[string]any{}
		var deleted int64
		for _, tid := range ids {
			code, text := s.mdcRequest(fmt.Sprintf("/api/tasks/%d", tid), nil, "DELETE")
			n := int64(0)
			if j := jsonObj(text); j != nil {
				if v, ok := mapInt64(j, "deleted_task_count"); ok && v != 0 {
					n = v
				} else if v, ok := mapInt64(j, "total_count"); ok {
					n = v
				}
			}
			deleted += n
			out = append(out, map[string]any{"id": tid, "code": code, "deleted": n, "body": truncateRunes(text, 300)})
		}
		s.invalidateStats()
		s.invalidateMdcDirs()
		bad := []map[string]any{}
		for _, o := range out {
			if numInt(o["code"]) >= 400 {
				bad = append(bad, o)
			}
		}
		status := 200
		if len(bad) > 0 {
			status = 207
		}
		writeJSON(w, status, map[string]any{"deleted": deleted, "results": out, "failed": bad})
	case "retranslate", "reorganize":
		p := "/api/tasks/retranslate"
		if act == "reorganize" {
			p = "/api/tasks/reorganize"
		}
		code, text := s.mdcRequest(p, map[string]any{"task_ids": ids}, "POST")
		s.invalidateStats()
		if text == "" {
			text = "{}"
		}
		writeRaw(w, code, "application/json; charset=utf-8", []byte(text))
	case "restart", "stop":
		out := []map[string]any{}
		for _, tid := range ids {
			action := "restart"
			if act == "stop" {
				action = "stop"
			}
			code, text := s.mdcRequest(fmt.Sprintf("/api/tasks/%d/%s", tid, action), map[string]any{}, "POST")
			out = append(out, map[string]any{"id": tid, "code": code, "body": truncateRunes(text, 300)})
		}
		s.invalidateStats()
		bad := []map[string]any{}
		for _, o := range out {
			if numInt(o["code"]) >= 400 {
				bad = append(bad, o)
			}
		}
		status := 200
		if len(bad) > 0 {
			status = 207
		}
		writeJSON(w, status, map[string]any{"results": out, "failed": bad})
	default:
		writeErr(w, 400, "unknown action")
	}
}

func (s *Server) handleEmbyAction(w http.ResponseWriter, r *http.Request) {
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
	act := pyStr(req["action"])
	iid := pyStr(req["id"])
	if !hexIDRe.MatchString(iid) {
		writeErr(w, 400, "bad id")
		return
	}
	if s.denyItemAccess(w, r, iid, false) {
		return
	}
	if s.catUsable() != nil && s.catItemByPublic(iid) != nil &&
		(act == "favorite" || act == "unfavorite" || act == "played" || act == "unplayed") {
		fileID := mapInt64Must(req, "file_id")
		if s.catalogAction(iid, act, fileID, s.reqUserKey(r)) {
			writeJSON(w, 200, map[string]any{"ok": true, "local": true, "catalog": true, "file_id": fileID})
			return
		}
	}
	status, payload := s.embyAction(act, iid)
	writeJSON(w, status, payload)
}

func (s *Server) handleEmbyProgress(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	iid := pyStr(req["id"])
	if !hexIDRe.MatchString(iid) {
		writeErr(w, 400, "bad id")
		return
	}
	if s.denyItemAccess(w, r, iid, true) {
		return
	}
	if s.catUsable() != nil && s.catItemByPublic(iid) != nil {
		ticks := mapInt64Must(req, "ticks")
		durTicks := mapInt64Must(req, "duration_ticks")
		stopped, _ := req["stopped"].(bool)
		s.catalogProgressSave(iid, pyStr(req["ver"]), ticks, durTicks, stopped, s.reqUserKey(r))
		writeJSON(w, 200, map[string]any{"ok": true, "local": true, "catalog": true})
		return
	}
	writeJSON(w, 200, s.embyProgress(req))
}

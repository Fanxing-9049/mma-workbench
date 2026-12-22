package server

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"mma/internal/store"
	"mma/internal/webhook"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ---- HTTP handlers ----

func (s *Server) handleWebhookEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := parseLimit(q.Get("limit"), 100)
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	wantLevel := strings.ToLower(strings.TrimSpace(q.Get("level")))
	wantCat := strings.ToLower(strings.TrimSpace(q.Get("category")))
	wantAction := strings.ToLower(strings.TrimSpace(q.Get("action")))
	needle := strings.ToLower(strings.TrimSpace(q.Get("q")))
	match := func(ev webhookEvent) bool {
		if wantLevel != "" && ev.Level != wantLevel {
			return false
		}
		if wantCat != "" && !strings.HasPrefix(ev.Category, wantCat) {
			return false
		}
		if wantAction != "" {
			act := strings.ToLower(ev.Action)
			ok := strings.HasPrefix(act, wantAction)
			if !ok && strings.HasSuffix(wantAction, "*") {
				ok = strings.HasPrefix(act, strings.TrimSuffix(wantAction, "*"))
			}
			if !ok {
				return false
			}
		}
		if needle != "" {
			hay := strings.ToLower(ev.Action + " " + ev.Category + " " + ev.Message + " " + ev.Level)
			if !strings.Contains(hay, needle) {
				return false
			}
		}
		return true
	}
	s.whMu.Lock()
	out := make([]webhookEvent, 0, limit)
	total := 0
	for i := len(s.whRecent) - 1; i >= 0; i-- {
		ev := s.whRecent[i]
		if !match(ev) {
			continue
		}
		total++
		if len(out) < limit {
			out = append(out, ev)
		}
	}
	s.whMu.Unlock()
	writeJSON(w, 200, map[string]any{"events": out, "total": total})
}

func (s *Server) webhookLogFilter(q url.Values) webhook.LogFilter {
	f := webhook.LogFilter{
		Level: q.Get("level"), Category: q.Get("category"), Action: q.Get("action"),
		Ok: q.Get("ok"), Q: q.Get("q"),
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(q.Get("since")), 10, 64); err == nil && v > 0 {
		f.Since = v
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(q.Get("until")), 10, 64); err == nil && v > 0 {
		f.Until = v
	}
	return f
}

func (s *Server) handleWebhookLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := parseLimit(q.Get("limit"), 50)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	offset := 0
	if v, err := strconv.Atoi(strings.TrimSpace(q.Get("offset"))); err == nil && v > 0 {
		offset = v
	}
	if strings.EqualFold(strings.TrimSpace(q.Get("format")), "csv") {
		st := s.ensureAuthStore()
		if st == nil || st.db == nil {
			writeErr(w, 500, "state db unavailable")
			return
		}
		rows2, err := webhook.LogExport(st.db, s.webhookLogFilter(q), 5000)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="webhook_log.csv"`)
		w.Header().Set("Cache-Control", "no-store")
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"id", "ts", "time", "event_id", "action", "level", "category", "message", "endpoint", "url", "ok", "status", "error", "attempts", "duration_ms"})
		for _, r := range rows2 {
			ts, _ := strconv.ParseInt(store.PyStr(r["ts"]), 10, 64)
			_ = cw.Write([]string{
				store.PyStr(r["id"]), store.PyStr(r["ts"]), time.Unix(ts, 0).Format(time.RFC3339),
				store.PyStr(r["event_id"]), store.PyStr(r["action"]), store.PyStr(r["level"]), store.PyStr(r["category"]),
				store.PyStr(r["message"]), store.PyStr(r["endpoint"]), store.PyStr(r["url"]), store.PyStr(r["ok"]),
				store.PyStr(r["status"]), store.PyStr(r["error"]), store.PyStr(r["attempts"]), store.PyStr(r["duration_ms"]),
			})
		}
		cw.Flush()
		return
	}
	rows := []map[string]any{}
	total := 0
	if st := s.ensureAuthStore(); st != nil && st.db != nil {
		rows, total = webhook.LogList(st.db, s.webhookLogFilter(q), limit, offset)
	}
	writeJSON(w, 200, map[string]any{"items": rows, "total": total, "limit": limit, "offset": offset})
}

// handleWebhookRetry re-delivers one recorded event (by delivery row id) to
// the endpoint it originally targeted, using the current endpoint config
// (secret, URL) and the stored event payload.
func (s *Server) handleWebhookRetry(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeJSON(w, 413, map[string]any{"ok": false, "error": "too large"})
		return
	}
	var req struct {
		ID     int64 `json:"id"`
		Failed bool  `json:"failed"`
		Limit  int   `json:"limit"`
	}
	if err := json.Unmarshal(body, &req); err != nil || (req.ID <= 0 && !req.Failed) {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "需要 id 或 failed:true"})
		return
	}
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "state db unavailable"})
		return
	}
	if req.ID <= 0 {
		// Batch retry: most recent failed deliveries (default 20, max 50).
		lim := req.Limit
		if lim <= 0 {
			lim = 20
		}
		if lim > 50 {
			lim = 50
		}
		rows, err := queryMaps(st.db, `select id from webhook_delivery where ok = 0 order by id desc limit ?`, lim)
		if err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		results := []map[string]any{}
		succeeded, failed := 0, 0
		for _, r := range rows {
			id, _ := strconv.ParseInt(store.PyStr(r["id"]), 10, 64)
			res := s.webhookRetryOne(st, id)
			results = append(results, res)
			if ok, _ := res["ok"].(bool); ok {
				succeeded++
			} else {
				failed++
			}
		}
		writeJSON(w, 200, map[string]any{"ok": failed == 0, "tried": len(results), "succeeded": succeeded, "failed": failed, "results": results})
		return
	}
	res := s.webhookRetryOne(st, req.ID)
	code := 200
	if res["not_found"] == true {
		code = 404
	} else if res["ok"] != true && res["error"] != "" && res["status"] == 0 && res["event_id"] == nil {
		code = 400
	}
	writeJSON(w, code, res)
}

// webhookRetryOne re-delivers one recorded delivery row.
func (s *Server) webhookRetryOne(st *authStore, id int64) map[string]any {
	return s.wh.RetryOne(st.db, id)
}

func (s *Server) handleWebhookTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 8192)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	var req struct {
		Index  *int   `json:"index"`
		URL    string `json:"url"`
		Secret string `json:"secret"`
	}
	if len(bytes.TrimSpace(body)) > 0 {
		_ = json.Unmarshal(body, &req)
	}
	_, _, eps := s.webhookConfig()
	targets := []webhookEndpoint{}
	switch {
	case strings.TrimSpace(req.URL) != "":
		targets = append(targets, webhookEndpoint{Name: "test", URL: strings.TrimSpace(req.URL), Secret: strings.TrimSpace(req.Secret), MinLevel: "info", Enabled: true})
	case req.Index != nil:
		if *req.Index >= 0 && *req.Index < len(eps) {
			ep := eps[*req.Index]
			ep.Enabled = true
			targets = append(targets, ep)
		}
	default:
		for _, ep := range eps {
			if ep.Enabled {
				targets = append(targets, ep)
			}
		}
	}
	if len(targets) == 0 {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "没有启用的 Webhook 端点", "results": []any{}})
		return
	}
	ev := webhookEvent{
		ID: newEventID(), TS: time.Now().Unix(), Level: "info", Category: "system",
		Action: "webhook.test", Message: "MMA Webhook 测试消息", Data: map[string]any{"source": "admin-test"}, Server: "MMA",
	}
	raw, _ := json.Marshal(ev)
	results := make([]webhookResult, 0, len(targets))
	allOK := true
	for _, ep := range targets {
		ok, status, errText, dur := s.webhookPost(ep, ev, raw)
		if !ok {
			allOK = false
		}
		results = append(results, webhookResult{Name: ep.Name, URL: ep.URL, OK: ok, Status: status, Error: errText, Attempts: 1, Duration: dur})
		s.webhookRecord(ev, ep.Name, ep.URL, ok, status, errText, 1, dur)
	}
	writeJSON(w, 200, map[string]any{"ok": allOK, "results": results})
}

// webhookEndpointsForPayload returns endpoints with secrets masked for the
// system-config response; secret_set tells the UI a secret is stored.
func (s *Server) webhookEndpointsForPayload() []map[string]any {
	_, _, eps := s.webhookConfig()
	out := make([]map[string]any, 0, len(eps))
	for _, ep := range eps {
		out = append(out, map[string]any{
			"name": ep.Name, "url": ep.URL, "events": ep.Events, "min_level": ep.MinLevel,
			"enabled": ep.Enabled, "secret_set": ep.Secret != "",
		})
	}
	return out
}

// mergeWebhookSecrets fills empty secrets in incoming endpoints from the
// previously stored ones (matched by URL) so the UI never has to echo secrets.
func mergeWebhookSecrets(incoming, old []webhookEndpoint) []webhookEndpoint {
	return webhook.MergeSecrets(incoming, old)
}

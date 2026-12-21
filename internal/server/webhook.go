package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ---- Webhook / event stream ----
//
// emit() is the single entry point for operational events (errors and notable
// actions). Events are kept in a small in-memory ring for the admin UI, pushed
// to /api/events SSE clients, and delivered to configured webhook endpoints
// asynchronously with HMAC signing and retries.

type webhookEvent struct {
	ID       string         `json:"id"`
	TS       int64          `json:"ts"`
	Level    string         `json:"level"`
	Category string         `json:"category"`
	Action   string         `json:"action"`
	Message  string         `json:"message"`
	Data     map[string]any `json:"data,omitempty"`
	Server   string         `json:"server"`
}

type webhookEndpoint struct {
	Name     string   `json:"name"`
	URL      string   `json:"url"`
	Secret   string   `json:"secret"`
	Events   []string `json:"events"`
	MinLevel string   `json:"min_level"`
	Enabled  bool     `json:"enabled"`
}

type webhookResult struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	OK       bool   `json:"ok"`
	Status   int    `json:"status"`
	Error    string `json:"error,omitempty"`
	Attempts int    `json:"attempts"`
	Duration int64  `json:"duration_ms"`
}

var webhookRetryDelays = []time.Duration{2 * time.Second, 15 * time.Second, 60 * time.Second}

// newWebhookClient builds the per-server webhook HTTP client.
func newWebhookClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		// Never follow redirects: a redirect could point at a private address and
		// bypass the URL validation done before the request.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func webhookLevelRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "error", "critical", "fatal":
		return 3
	case "warn", "warning":
		return 2
	default:
		return 1
	}
}

func (s *Server) webhookConfig() (enabled, allowPrivate bool, eps []webhookEndpoint) {
	m := s.sysCfgSnapshot()
	v := strings.ToLower(strings.TrimSpace(pyStr(m["webhook_enabled"])))
	sysEnabled := v == "1" || v == "true" || v == "on"
	pv := strings.ToLower(strings.TrimSpace(pyStr(m["webhook_allow_private"])))
	allowPrivate = pv == "1" || pv == "true" || pv == "on"
	// Endpoints may also be declared in mma.yaml (top-level `webhooks:`), which
	// is handy for container deployments that manage config as a file. YAML
	// endpoints are always active (unless their own enabled is false) and are
	// independent of the admin UI's global toggle.
	raw := s.cfgStore.load()
	switch yw := raw["webhooks"].(type) {
	case []any:
		eps = append(eps, parseYAMLWebhookList(yw)...)
	case map[string]any:
		if b, ok := yw["allow_private"].(bool); ok && b {
			allowPrivate = true
		}
		if l, ok := yw["endpoints"].([]any); ok {
			eps = append(eps, parseYAMLWebhookList(l)...)
		}
	}
	if sysEnabled {
		eps = append(eps, parseWebhookEndpoints(m["webhook_endpoints"])...)
	}
	enabled = sysEnabled || len(eps) > 0
	return
}

// parseYAMLWebhookList parses webhook endpoints declared in mma.yaml. Unlike
// the UI-managed JSON, `enabled` defaults to true when omitted.
func parseYAMLWebhookList(list []any) []webhookEndpoint {
	out := make([]webhookEndpoint, 0, len(list))
	for i, item := range list {
		mm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		ep := webhookEndpoint{
			Name:     strings.TrimSpace(pyStr(mm["name"])),
			URL:      strings.TrimSpace(pyStr(mm["url"])),
			Secret:   strings.TrimSpace(pyStr(mm["secret"])),
			MinLevel: strings.ToLower(strings.TrimSpace(pyStr(mm["min_level"]))),
			Enabled:  true,
		}
		if ep.MinLevel == "" {
			ep.MinLevel = "info"
		}
		if ep.Name == "" {
			ep.Name = fmt.Sprintf("yaml-%d", i+1)
		}
		if b, ok := mm["enabled"].(bool); ok {
			ep.Enabled = b
		}
		if evs, ok := mm["events"].([]any); ok {
			for _, e := range evs {
				if p := strings.TrimSpace(pyStr(e)); p != "" {
					ep.Events = append(ep.Events, p)
				}
			}
		} else if str := strings.TrimSpace(pyStr(mm["events"])); str != "" {
			for _, p := range strings.Split(str, ",") {
				if p = strings.TrimSpace(p); p != "" {
					ep.Events = append(ep.Events, p)
				}
			}
		}
		if ep.URL != "" {
			out = append(out, ep)
		}
	}
	return out
}

func parseWebhookEndpoints(v any) []webhookEndpoint {
	var eps []webhookEndpoint
	switch x := v.(type) {
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return nil
		}
		if err := json.Unmarshal([]byte(x), &eps); err != nil {
			return nil
		}
	case []any:
		b, _ := json.Marshal(x)
		_ = json.Unmarshal(b, &eps)
	case []webhookEndpoint:
		eps = x
	}
	out := make([]webhookEndpoint, 0, len(eps))
	for i, ep := range eps {
		ep.Name = strings.TrimSpace(ep.Name)
		ep.URL = strings.TrimSpace(ep.URL)
		ep.Secret = strings.TrimSpace(ep.Secret)
		ep.MinLevel = strings.ToLower(strings.TrimSpace(ep.MinLevel))
		if ep.MinLevel == "" {
			ep.MinLevel = "info"
		}
		if ep.Name == "" {
			ep.Name = fmt.Sprintf("endpoint-%d", i+1)
		}
		if ep.URL == "" {
			continue
		}
		out = append(out, ep)
	}
	return out
}

func webhookEndpointMatches(ep webhookEndpoint, level, category, action string) bool {
	if !ep.Enabled {
		return false
	}
	if webhookLevelRank(level) < webhookLevelRank(ep.MinLevel) {
		return false
	}
	if len(ep.Events) == 0 {
		return true
	}
	for _, raw := range ep.Events {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		act := strings.ToLower(action)
		cat := strings.ToLower(category)
		switch {
		case pat == "*" || pat == "all":
			return true
		case pat == act || pat == cat:
			return true
		case strings.HasSuffix(pat, ".*"):
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(act, prefix) || strings.HasPrefix(cat, prefix) {
				return true
			}
		}
	}
	return false
}

func webhookAnyMatch(eps []webhookEndpoint, level, category, action string) bool {
	for _, ep := range eps {
		if webhookEndpointMatches(ep, level, category, action) {
			return true
		}
	}
	return false
}

func newEventID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("evt_%d_%s", time.Now().Unix(), hex.EncodeToString(b[:]))
}

// emit records an event for the recent-events ring, SSE clients and webhooks.
// It never blocks the caller. Returns the event id (empty when the event was
// skipped or deduplicated).
func (s *Server) emit(level, category, action, message string, data map[string]any) string {
	if s == nil {
		return ""
	}
	if level == "" {
		level = "info"
	}
	enabled, _, eps := s.webhookConfig()
	matched := enabled && webhookAnyMatch(eps, level, category, action)
	// High-frequency item events are only materialized when an endpoint
	// actually subscribes to them.
	if strings.HasPrefix(action, "item.") && !matched {
		return ""
	}
	ev := webhookEvent{
		ID: newEventID(), TS: time.Now().Unix(), Level: level, Category: category,
		Action: action, Message: message, Data: data, Server: "MMA",
	}
	// Suppress repeated identical events in the in-memory ring / SSE stream so
	// a noisy source (e.g. a client polling a 404 endpoint) cannot flush the
	// recent-events history. Delivery has its own dedupe below.
	if !s.webhookRingSuppressed(ev) {
		s.whMu.Lock()
		s.whRecent = append(s.whRecent, ev)
		if len(s.whRecent) > 200 {
			s.whRecent = s.whRecent[len(s.whRecent)-200:]
		}
		s.whMu.Unlock()
		if s.events != nil {
			s.events.Broadcast("event", ev)
		}
	}
	if !matched {
		return ev.ID
	}
	if s.webhookDuplicate(ev) {
		return ""
	}
	s.ensureWebhookWorker()
	select {
	case s.webhookQ <- ev:
	default:
		s.webhookRecord(ev, "-", "", false, 0, "queue full, event dropped", 0, 0)
	}
	return ev.ID
}

// webhookSilenceSec returns the ring/SSE suppression window in seconds.
// system.webhook_silence_sec: empty = 60, "0" disables suppression.
func (s *Server) webhookSilenceSec() int {
	m := s.sysCfgSnapshot()
	raw := strings.TrimSpace(pyStr(m["webhook_silence_sec"]))
	if raw == "" {
		return 60
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 60
	}
	if n < 0 {
		n = 0
	}
	if n > 3600 {
		n = 3600
	}
	return n
}

func (s *Server) webhookRingSuppressed(ev webhookEvent) bool {
	win := s.webhookSilenceSec()
	if win <= 0 {
		return false
	}
	key := ev.Category + "|" + ev.Action + "|" + ev.Message
	now := time.Now().Unix()
	s.whMu.Lock()
	defer s.whMu.Unlock()
	if s.whSeen == nil {
		s.whSeen = map[string]int64{}
	}
	if len(s.whSeen) > 1024 {
		for k, t := range s.whSeen {
			if now-t > int64(win) {
				delete(s.whSeen, k)
			}
		}
	}
	if t, ok := s.whSeen[key]; ok && now-t < int64(win) {
		return true
	}
	s.whSeen[key] = now
	return false
}

func (s *Server) webhookDuplicate(ev webhookEvent) bool {
	key := ev.Category + "|" + ev.Action + "|" + ev.Message
	now := time.Now().Unix()
	s.whMu.Lock()
	defer s.whMu.Unlock()
	if s.whDedupe == nil {
		s.whDedupe = map[string]int64{}
	}
	if len(s.whDedupe) > 512 {
		for k, t := range s.whDedupe {
			if now-t > 120 {
				delete(s.whDedupe, k)
			}
		}
	}
	if t, ok := s.whDedupe[key]; ok && now-t < 60 {
		return true
	}
	s.whDedupe[key] = now
	return false
}

func (s *Server) ensureWebhookWorker() {
	s.webhookOnce.Do(func() {
		q := make(chan webhookEvent, 512)
		sem := make(chan struct{}, 8)
		stop := make(chan struct{})
		s.whMu.Lock()
		s.webhookQ, s.whSem, s.whStop = q, sem, stop
		s.whMu.Unlock()
		go s.webhookLoop(q, sem, stop)
	})
}

func (s *Server) webhookLoop(q chan webhookEvent, sem chan struct{}, stop chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case ev := <-q:
			enabled, _, eps := s.webhookConfig()
			if !enabled {
				continue
			}
			for _, ep := range eps {
				if !webhookEndpointMatches(ep, ev.Level, ev.Category, ev.Action) {
					continue
				}
				ep := ep
				select {
				case sem <- struct{}{}:
					go func() {
						defer func() { <-sem }()
						s.webhookDeliverWithRetry(ep, ev, stop)
					}()
				default:
					s.webhookRecord(ev, ep.Name, ep.URL, false, 0, "too many concurrent deliveries, dropped", 0, 0)
				}
			}
		}
	}
}

func (s *Server) webhookDeliverWithRetry(ep webhookEndpoint, ev webhookEvent, stop chan struct{}) {
	body, err := json.Marshal(ev)
	if err != nil {
		return
	}
	attempts := 0
	for {
		attempts++
		ok, status, errText, dur := s.webhookPost(ep, ev, body)
		if ok {
			s.webhookRecord(ev, ep.Name, ep.URL, true, status, "", attempts, dur)
			return
		}
		if attempts > len(webhookRetryDelays) {
			s.webhookRecord(ev, ep.Name, ep.URL, false, status, errText, attempts, dur)
			log.Printf("[webhook] %s -> %s failed after %d attempts: %s", ev.Action, ep.Name, attempts, errText)
			return
		}
		select {
		case <-time.After(webhookRetryDelays[attempts-1]):
		case <-stop:
			s.webhookRecord(ev, ep.Name, ep.URL, false, status, "stopped: "+errText, attempts, dur)
			return
		}
	}
}

// webhookPost sends one signed delivery. It validates the target URL (scheme,
// private-address policy) on every attempt.
func (s *Server) webhookPost(ep webhookEndpoint, ev webhookEvent, body []byte) (ok bool, status int, errText string, durMs int64) {
	_, allowPrivate, _ := s.webhookConfig()
	pu, err := url.Parse(ep.URL)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Hostname() == "" {
		return false, 0, "invalid endpoint url", 0
	}
	if isPrivateMediaHost(pu.Hostname()) && !allowPrivate && !s.cfg.ProxyAllow[pu.Hostname()] {
		return false, 0, "private address not allowed (enable allow_private)", 0
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req, err := http.NewRequest(http.MethodPost, ep.URL, bytes.NewReader(body))
	if err != nil {
		return false, 0, err.Error(), 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MMA-Webhook/1.0")
	req.Header.Set("X-MMA-Event", ev.Action)
	req.Header.Set("X-MMA-Delivery", ev.ID)
	req.Header.Set("X-MMA-Timestamp", ts)
	if ep.Secret != "" {
		mac := hmac.New(sha256.New, []byte(ep.Secret))
		mac.Write([]byte(ts + "."))
		mac.Write(body)
		req.Header.Set("X-MMA-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	start := time.Now()
	client := s.webhookClient
	if client == nil {
		client = newWebhookClient()
	}
	resp, err := client.Do(req)
	durMs = time.Since(start).Milliseconds()
	if err != nil {
		return false, 0, err.Error(), durMs
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, resp.StatusCode, fmt.Sprintf("http %d", resp.StatusCode), durMs
	}
	return true, resp.StatusCode, "", durMs
}

func (s *Server) webhookRecord(ev webhookEvent, epName, epURL string, ok bool, status int, errText string, attempts int, durMs int64) {
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	payloadText := ""
	if b, err := json.Marshal(ev); err == nil && len(b) <= 32768 {
		payloadText = string(b)
	}
	_, _ = st.db.Exec(`insert into webhook_delivery(ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms,payload)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		time.Now().Unix(), ev.ID, ev.Action, ev.Level, ev.Category, ev.Message, epName, epURL, okInt, status, errText, attempts, durMs, payloadText)
	// Keep the table bounded.
	_, _ = st.db.Exec(`delete from webhook_delivery where id <= (select coalesce(max(id),0) from webhook_delivery) - 1000`)
}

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

// webhookLikeEscaper escapes LIKE wildcards so user search text matches literally.
func webhookLikeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.ToLower(s)) + "%"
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
	where := []string{"1=1"}
	args := []any{}
	if v := strings.ToLower(strings.TrimSpace(q.Get("level"))); v != "" {
		where = append(where, "lower(level) = ?")
		args = append(args, v)
	}
	if v := strings.ToLower(strings.TrimSpace(q.Get("category"))); v != "" {
		where = append(where, "lower(category) like ? escape '\\'")
		args = append(args, strings.ToLower(v)+"%")
	}
	if v := strings.ToLower(strings.TrimSpace(q.Get("action"))); v != "" {
		where = append(where, "lower(action) like ? escape '\\'")
		args = append(args, strings.ToLower(v)+"%")
	}
	if v := strings.TrimSpace(q.Get("ok")); v != "" {
		if v == "1" || strings.EqualFold(v, "true") {
			where = append(where, "ok = 1")
		} else if v == "0" || strings.EqualFold(v, "false") {
			where = append(where, "ok = 0")
		}
	}
	if v := strings.TrimSpace(q.Get("q")); v != "" {
		pat := webhookLikeEscape(v)
		where = append(where, `(lower(message) like ? escape '\' or lower(endpoint) like ? escape '\' or lower(url) like ? escape '\' or lower(action) like ? escape '\' or lower(error) like ? escape '\')`)
		args = append(args, pat, pat, pat, pat, pat)
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(q.Get("since")), 10, 64); err == nil && v > 0 {
		where = append(where, "ts >= ?")
		args = append(args, v)
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(q.Get("until")), 10, 64); err == nil && v > 0 {
		where = append(where, "ts <= ?")
		args = append(args, v)
	}
	cond := strings.Join(where, " and ")
	if strings.EqualFold(strings.TrimSpace(q.Get("format")), "csv") {
		st := s.ensureAuthStore()
		if st == nil || st.db == nil {
			writeErr(w, 500, "state db unavailable")
			return
		}
		allArgs := append(append([]any{}, args...), 5000)
		rows2, err := queryMaps(st.db, `select id,ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms
			from webhook_delivery where `+cond+` order by id desc limit ?`, allArgs...)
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
			ts, _ := strconv.ParseInt(pyStr(r["ts"]), 10, 64)
			_ = cw.Write([]string{
				pyStr(r["id"]), pyStr(r["ts"]), time.Unix(ts, 0).Format(time.RFC3339),
				pyStr(r["event_id"]), pyStr(r["action"]), pyStr(r["level"]), pyStr(r["category"]),
				pyStr(r["message"]), pyStr(r["endpoint"]), pyStr(r["url"]), pyStr(r["ok"]),
				pyStr(r["status"]), pyStr(r["error"]), pyStr(r["attempts"]), pyStr(r["duration_ms"]),
			})
		}
		cw.Flush()
		return
	}
	rows := []map[string]any{}
	total := 0
	if st := s.ensureAuthStore(); st != nil && st.db != nil {
		_ = st.db.QueryRow(`select count(*) from webhook_delivery where `+cond, args...).Scan(&total)
		listArgs := append(append([]any{}, args...), limit, offset)
		if q2, err := queryMaps(st.db, `select id,ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms
			from webhook_delivery where `+cond+` order by id desc limit ? offset ?`, listArgs...); err == nil {
			rows = q2
		}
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
			id, _ := strconv.ParseInt(pyStr(r["id"]), 10, 64)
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

// webhookRetryOne re-delivers one recorded delivery row. Returns a result map
// with ok/status/error/duration_ms/event_id, or not_found/error on failure.
func (s *Server) webhookRetryOne(st *authStore, id int64) map[string]any {
	rows, err := queryMaps(st.db, `select id,event_id,action,level,category,message,endpoint,url,payload from webhook_delivery where id = ?`, id)
	if err != nil || len(rows) == 0 {
		return map[string]any{"id": id, "ok": false, "not_found": true, "error": "投递记录不存在"}
	}
	row := rows[0]
	rowURL := pyStr(row["url"])
	_, _, eps := s.webhookConfig()
	var ep *webhookEndpoint
	for i := range eps {
		if eps[i].URL == rowURL {
			ep = &eps[i]
			break
		}
	}
	if ep == nil {
		return map[string]any{"id": id, "ok": false, "error": "端点已不在配置中: " + rowURL}
	}
	var ev webhookEvent
	if p := pyStr(row["payload"]); p != "" {
		_ = json.Unmarshal([]byte(p), &ev)
	}
	if ev.Action == "" {
		ev.Action = pyStr(row["action"])
		ev.Level = pyStr(row["level"])
		ev.Category = pyStr(row["category"])
		ev.Message = pyStr(row["message"])
	}
	ev.ID = newEventID()
	ev.TS = time.Now().Unix()
	ev.Server = "MMA"
	payload, err := json.Marshal(ev)
	if err != nil {
		return map[string]any{"id": id, "ok": false, "error": err.Error()}
	}
	ok, status, errText, durMs := s.webhookPost(*ep, ev, payload)
	s.webhookRecord(ev, ep.Name, ep.URL, ok, status, errText, 1, durMs)
	return map[string]any{"id": id, "ok": ok, "status": status, "error": errText, "duration_ms": durMs, "event_id": ev.ID}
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
	oldByURL := map[string]string{}
	for _, ep := range old {
		if ep.URL != "" && ep.Secret != "" {
			oldByURL[ep.URL] = ep.Secret
		}
	}
	for i := range incoming {
		if incoming[i].Secret == "" {
			if sec, ok := oldByURL[incoming[i].URL]; ok {
				incoming[i].Secret = sec
			}
		}
	}
	return incoming
}

// startMdcTaskWatch polls mdc_ng.db for newly failed scraping tasks and emits
// mdc.task.failed events. Historical failures present at startup are treated
// as baseline and not emitted.
func (s *Server) startMdcTaskWatch() {
	if strings.TrimSpace(s.cfg.MdcDB) == "" {
		return
	}
	s.mdcWatchOnce.Do(func() {
		stop := make(chan struct{})
		s.mdcWatchMu.Lock()
		s.mdcWatchStop = stop
		s.mdcWatchMu.Unlock()
		go s.mdcTaskWatchLoop(stop)
	})
}

func (s *Server) mdcTaskWatchLoop(stop chan struct{}) {
	st := &mdcWatchState{seen: map[int64]bool{}}
	// First pass builds the baseline immediately, then poll every 30s.
	st.tick(s)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			st.tick(s)
		}
	}
}

type mdcWatchState struct {
	seen map[int64]bool
	init bool
}

func (st *mdcWatchState) tick(s *Server) {
	db, err := s.mdcDB()
	if err != nil {
		return
	}
	rows, err := queryMaps(db, `select id,number,title,error_message from task where status=-1 order by id desc limit 100`)
	if err != nil {
		return
	}
	if !st.init {
		for _, r := range rows {
			st.seen[int64(numInt(r["id"]))] = true
		}
		st.init = true
		return
	}
	if len(st.seen) > 2000 {
		cur := map[int64]bool{}
		for _, r := range rows {
			cur[int64(numInt(r["id"]))] = true
		}
		st.seen = cur
	}
	for _, r := range rows {
		id := int64(numInt(r["id"]))
		if id == 0 || st.seen[id] {
			continue
		}
		st.seen[id] = true
		num := pyStr(r["number"])
		title := pyStr(r["title"])
		errMsg := pyStr(r["error_message"])
		msg := fmt.Sprintf("MDC 任务失败 #%d %s %s", id, num, title)
		if errMsg != "" {
			msg += ": " + errMsg
		}
		s.emit("error", "mdc", "mdc.task.failed", msg, map[string]any{
			"task_id": id, "number": num, "title": title, "error": errMsg,
		})
	}
}

// handleWebhookInbound accepts external events into the same event stream.
// It is exempt from session auth and instead requires the configured
// webhook_inbound_token (X-MMA-Token header, Authorization: Bearer, or ?token=).
func (s *Server) handleWebhookInbound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	token := strings.TrimSpace(pyStr(s.sysCfgSnapshot()["webhook_inbound_token"]))
	if token == "" {
		writeJSON(w, 403, map[string]any{"ok": false, "error": "inbound webhook disabled"})
		return
	}
	got := strings.TrimSpace(r.Header.Get("X-MMA-Token"))
	if got == "" {
		if a := strings.TrimSpace(r.Header.Get("Authorization")); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
			got = strings.TrimSpace(a[7:])
		}
	}
	if got == "" {
		got = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		writeJSON(w, 401, map[string]any{"ok": false, "error": "bad token"})
		return
	}
	body, tooBig := readBody(r, 16384)
	if tooBig {
		writeJSON(w, 413, map[string]any{"ok": false, "error": "too large"})
		return
	}
	var in struct {
		Level    string         `json:"level"`
		Category string         `json:"category"`
		Action   string         `json:"action"`
		Message  string         `json:"message"`
		Data     map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "bad json"})
		return
	}
	level := strings.ToLower(strings.TrimSpace(in.Level))
	switch level {
	case "error", "critical", "fatal":
		level = "error"
	case "warn", "warning":
		level = "warn"
	default:
		level = "info"
	}
	clean := func(v, def string, max int) string {
		var b strings.Builder
		for _, c := range strings.ToLower(strings.TrimSpace(v)) {
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
				b.WriteRune(c)
			}
		}
		out := strings.Trim(b.String(), ".")
		if out == "" {
			out = def
		}
		if len(out) > max {
			out = out[:max]
		}
		return out
	}
	category := clean(in.Category, "external", 32)
	rawAction := clean(in.Action, "", 64)
	action := category + ".event"
	if rawAction != "" {
		if strings.HasPrefix(rawAction, category+".") {
			action = rawAction
		} else {
			action = category + "." + rawAction
		}
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		msg = "外部事件"
	}
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	id := s.emit(level, category, action, msg, in.Data)
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

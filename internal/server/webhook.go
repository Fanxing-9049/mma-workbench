package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/subtle"
	"crypto/rand"
	"crypto/sha256"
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

var webhookClient = &http.Client{
	Timeout: 8 * time.Second,
	// Never follow redirects: a redirect could point at a private address and
	// bypass the URL validation done before the request.
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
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
			Name: strings.TrimSpace(pyStr(mm["name"])),
			URL:  strings.TrimSpace(pyStr(mm["url"])),
			Secret: strings.TrimSpace(pyStr(mm["secret"])),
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
	s.whMu.Lock()
	s.whRecent = append(s.whRecent, ev)
	if len(s.whRecent) > 200 {
		s.whRecent = s.whRecent[len(s.whRecent)-200:]
	}
	s.whMu.Unlock()
	if s.events != nil {
		s.events.broadcast("event", ev)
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
	resp, err := webhookClient.Do(req)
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
	_, _ = st.db.Exec(`insert into webhook_delivery(ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		time.Now().Unix(), ev.ID, ev.Action, ev.Level, ev.Category, ev.Message, epName, epURL, okInt, status, errText, attempts, durMs)
	// Keep the table bounded.
	_, _ = st.db.Exec(`delete from webhook_delivery where id <= (select coalesce(max(id),0) from webhook_delivery) - 1000`)
}

// ---- HTTP handlers ----

func (s *Server) handleWebhookEvents(w http.ResponseWriter, r *http.Request) {
	limit := parseLimit(r.URL.Query().Get("limit"), 100)
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	s.whMu.Lock()
	total := len(s.whRecent)
	out := make([]webhookEvent, 0, limit)
	for i := len(s.whRecent) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, s.whRecent[i])
	}
	s.whMu.Unlock()
	writeJSON(w, 200, map[string]any{"events": out, "total": total})
}

func (s *Server) handleWebhookLog(w http.ResponseWriter, r *http.Request) {
	limit := parseLimit(r.URL.Query().Get("limit"), 50)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows := []map[string]any{}
	if st := s.ensureAuthStore(); st != nil && st.db != nil {
		if q, err := queryMaps(st.db, `select id,ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms
			from webhook_delivery order by id desc limit ?`, limit); err == nil {
			rows = q
		}
	}
	writeJSON(w, 200, map[string]any{"items": rows})
}

func (s *Server) handleWebhookTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 8192)
	if tooBig {
		writeJSON(w, 413, map[string]any{"error": "too large"})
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

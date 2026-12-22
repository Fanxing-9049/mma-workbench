package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"mma/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func setWebhookCfg(t *testing.T, s *Server, enabled, allowPrivate bool, eps []webhookEndpoint) {
	t.Helper()
	b, _ := json.Marshal(eps)
	en := "0"
	if enabled {
		en = "1"
	}
	ap := "0"
	if allowPrivate {
		ap = "1"
	}
	err := s.cfgStore.Update(func(d map[string]any) error {
		sys := store.AsMap(d["system"])
		if sys == nil {
			sys = map[string]any{}
		}
		sys["webhook_enabled"] = en
		sys["webhook_allow_private"] = ap
		sys["webhook_endpoints"] = string(b)
		d["system"] = sys
		return nil
	})
	if err != nil {
		t.Fatalf("cfg update: %v", err)
	}
}

type whCapture struct {
	mu      sync.Mutex
	reqs    []map[string]any
	bodies  [][]byte
	headers []http.Header
	ch      chan struct{}
}

func newWHReceiver() (*httptest.Server, *whCapture) {
	c := &whCapture{ch: make(chan struct{}, 16)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.reqs = append(c.reqs, map[string]any{"method": r.Method, "path": r.URL.Path})
		c.bodies = append(c.bodies, body)
		c.headers = append(c.headers, r.Header.Clone())
		c.mu.Unlock()
		select {
		case c.ch <- struct{}{}:
		default:
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	}))
	return srv, c
}

func (c *whCapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.reqs)
}

func (c *whCapture) last() ([]byte, http.Header) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.bodies) == 0 {
		return nil, nil
	}
	return c.bodies[len(c.bodies)-1], c.headers[len(c.headers)-1]
}

func TestWebhookDeliverySignatureAndFilter(t *testing.T) {
	recv, cap := newWHReceiver()
	defer recv.Close()
	s := newAuthServer(t, t.TempDir())
	setWebhookCfg(t, s, true, true, []webhookEndpoint{{
		Name: "test", URL: recv.URL, Secret: "s3cr3t", Events: []string{"scan.*", "auth.*"}, MinLevel: "info", Enabled: true,
	}})

	// Matching event is delivered.
	s.emit("error", "scan", "scan.error", "boom", map[string]any{"lib": "x"})
	select {
	case <-cap.ch:
	case <-time.After(4 * time.Second):
		t.Fatal("webhook not delivered")
	}
	body, hdr := cap.last()
	if hdr.Get("X-MMA-Event") != "scan.error" {
		t.Fatalf("X-MMA-Event = %q", hdr.Get("X-MMA-Event"))
	}
	if hdr.Get("X-MMA-Delivery") == "" || hdr.Get("X-MMA-Timestamp") == "" {
		t.Fatalf("missing delivery/timestamp headers")
	}
	mac := hmac.New(sha256.New, []byte("s3cr3t"))
	mac.Write([]byte(hdr.Get("X-MMA-Timestamp") + "."))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if hdr.Get("X-MMA-Signature") != want {
		t.Fatalf("signature mismatch: got %q want %q", hdr.Get("X-MMA-Signature"), want)
	}
	var ev webhookEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		t.Fatalf("bad body: %v", err)
	}
	if ev.Action != "scan.error" || ev.Level != "error" || ev.Category != "scan" || ev.Message != "boom" || ev.Server != "MMA" {
		t.Fatalf("unexpected event: %+v", ev)
	}
	if ev.Data["lib"] != "x" {
		t.Fatalf("missing data: %+v", ev.Data)
	}

	// Non-matching category is filtered out.
	s.emit("info", "notify", "notify.ok", "hello", nil)
	select {
	case <-cap.ch:
		t.Fatal("filtered event was delivered")
	case <-time.After(400 * time.Millisecond):
	}
	if n := cap.count(); n != 1 {
		t.Fatalf("expected 1 delivery, got %d", n)
	}

	// item.* events are not materialized when nobody subscribes to them.
	s.emit("info", "item", "item.added", "x", nil)
	s.whMu.Lock()
	found := false
	for _, e := range s.whRecent {
		if e.Action == "item.added" {
			found = true
		}
	}
	s.whMu.Unlock()
	if found {
		t.Fatal("item.added should be gated when no endpoint subscribes")
	}

	// Delivery log recorded the successful delivery.
	st := s.ensureAuthStore()
	var okCount int
	if err := st.db.QueryRow(`select count(*) from webhook_delivery where ok=1 and action='scan.error'`).Scan(&okCount); err != nil {
		t.Fatal(err)
	}
	if okCount != 1 {
		t.Fatalf("delivery log ok count = %d", okCount)
	}

	// Recent events ring + handler expose the event.
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/webhook/events?limit=10", nil)
	s.handleWebhookEvents(rr, req)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"scan.error"`) {
		t.Fatalf("events handler: %d %s", rr.Code, rr.Body.String())
	}
}

func TestWebhookPrivateRejected(t *testing.T) {
	recv, cap := newWHReceiver()
	defer recv.Close()
	s := newAuthServer(t, t.TempDir())
	setWebhookCfg(t, s, true, false, nil)
	ep := webhookEndpoint{Name: "local", URL: recv.URL, Events: []string{"*"}, MinLevel: "info", Enabled: true}
	ev := webhookEvent{ID: "evt_x", TS: time.Now().Unix(), Level: "info", Category: "system", Action: "test", Message: "hi", Server: "MMA"}
	raw, _ := json.Marshal(ev)
	ok, status, errText, _ := s.webhookPost(ep, ev, raw)
	if ok || status != 0 || !strings.Contains(errText, "private") {
		t.Fatalf("expected private rejection, got ok=%v status=%d err=%q", ok, status, errText)
	}
	if cap.count() != 0 {
		t.Fatal("request reached private host despite policy")
	}

	// allow_private lets it through.
	setWebhookCfg(t, s, true, true, nil)
	ok, status, errText, _ = s.webhookPost(ep, ev, raw)
	if !ok || status != 200 {
		t.Fatalf("expected success with allow_private, got ok=%v status=%d err=%q", ok, status, errText)
	}
	if cap.count() != 1 {
		t.Fatalf("receiver count = %d", cap.count())
	}
}

func TestWebhookTestHandlerAndSecretMask(t *testing.T) {
	recv, cap := newWHReceiver()
	defer recv.Close()
	s := newAuthServer(t, t.TempDir())
	setWebhookCfg(t, s, true, true, []webhookEndpoint{{
		Name: "e1", URL: recv.URL, Secret: "topsecret", Events: []string{"*"}, MinLevel: "info", Enabled: true,
	}})

	// Payload masks secrets but reports secret_set.
	payload := s.systemConfigPayload()
	eps, _ := payload["webhook_endpoints"].([]map[string]any)
	if len(eps) != 1 || eps[0]["secret_set"] != true {
		t.Fatalf("payload endpoints = %#v", payload["webhook_endpoints"])
	}
	if _, has := eps[0]["secret"]; has {
		t.Fatal("secret must not be echoed in payload")
	}

	// Incoming endpoints with empty secret inherit the stored one by URL.
	old := parseWebhookEndpoints(s.sysCfgSnapshot()["webhook_endpoints"])
	incoming := parseWebhookEndpoints([]any{map[string]any{"name": "e1", "url": recv.URL, "enabled": true}})
	merged := mergeWebhookSecrets(incoming, old)
	if len(merged) != 1 || merged[0].Secret != "topsecret" {
		t.Fatalf("secret not merged: %+v", merged)
	}

	// POST /api/webhook/test sends a signed test event.
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/webhook/test", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	s.handleWebhookTest(rr, req)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"ok":true`) {
		t.Fatalf("test handler: %d %s", rr.Code, rr.Body.String())
	}
	if cap.count() != 1 {
		t.Fatalf("test delivery count = %d", cap.count())
	}
	body, hdr := cap.last()
	if hdr.Get("X-MMA-Event") != "webhook.test" || !strings.HasPrefix(hdr.Get("X-MMA-Signature"), "sha256=") {
		t.Fatalf("unexpected test headers: %v", hdr)
	}
	var ev webhookEvent
	_ = json.Unmarshal(body, &ev)
	if ev.Action != "webhook.test" {
		t.Fatalf("test event action = %q", ev.Action)
	}
}

func TestWebhookYAMLConfigAndDelivery(t *testing.T) {
	recv, cap := newWHReceiver()
	defer recv.Close()
	dir := t.TempDir()
	yamlCfg := "webhooks:\n  allow_private: true\n  endpoints:\n    - name: yaml-hook\n      url: " + recv.URL + "/y\n      secret: ysec\n      events: [\"mdc.*\"]\n      min_level: warn\n"
	if err := os.WriteFile(filepath.Join(dir, "mma.yaml"), []byte(yamlCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newAuthServer(t, dir)
	en, ap, eps := s.webhookConfig()
	if !en || !ap || len(eps) != 1 || eps[0].Name != "yaml-hook" || eps[0].Secret != "ysec" || !eps[0].Enabled {
		t.Fatalf("yaml config: enabled=%v allowPrivate=%v eps=%+v", en, ap, eps)
	}
	s.emit("error", "mdc", "mdc.task.failed", "task failed", map[string]any{"task_id": 7})
	select {
	case <-cap.ch:
	case <-time.After(4 * time.Second):
		t.Fatal("yaml webhook not delivered")
	}
	body, hdr := cap.last()
	if hdr.Get("X-MMA-Event") != "mdc.task.failed" {
		t.Fatalf("event header = %q", hdr.Get("X-MMA-Event"))
	}
	mac := hmac.New(sha256.New, []byte("ysec"))
	mac.Write([]byte(hdr.Get("X-MMA-Timestamp") + "."))
	mac.Write(body)
	if hdr.Get("X-MMA-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("yaml endpoint signature mismatch")
	}
	// Filter respected: info-level event below min_level warn.
	s.emit("info", "mdc", "mdc.note", "nope", nil)
	select {
	case <-cap.ch:
		t.Fatal("event below min_level delivered")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestMdcTaskWatchEmitsFailed(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mdc_ng.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table task(id integer primary key, number text, title text, error_message text, status integer)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into task(id,number,title,error_message,status) values(1,'OLD-001','old','old err',-1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s := newAuthServer(t, dir)
	s.cfg.MdcDB = dbPath
	st := &mdcWatchState{seen: map[int64]bool{}}
	st.tick(s) // baseline: historical failure not emitted
	s.whMu.Lock()
	for _, ev := range s.whRecent {
		if ev.Action == "mdc.task.failed" {
			s.whMu.Unlock()
			t.Fatalf("baseline failure should not be emitted: %+v", ev)
		}
	}
	s.whMu.Unlock()

	db2, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db2.Exec(`insert into task(id,number,title,error_message,status) values(2,'ABC-123','新片','disk full',-1)`); err != nil {
		t.Fatal(err)
	}
	db2.Close()
	st.tick(s)
	s.whMu.Lock()
	found := false
	for _, ev := range s.whRecent {
		if ev.Action == "mdc.task.failed" && strings.Contains(ev.Message, "ABC-123") && strings.Contains(ev.Message, "disk full") {
			found = true
		}
	}
	s.whMu.Unlock()
	if !found {
		t.Fatal("new mdc task failure not emitted")
	}
	// Second tick does not duplicate.
	before := len(s.whRecent)
	st.tick(s)
	if len(s.whRecent) != before {
		t.Fatalf("duplicate emit: %d -> %d", before, len(s.whRecent))
	}
}

func TestWebhookInbound(t *testing.T) {
	dir := t.TempDir()
	s := newAuthServer(t, dir)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	post := func(body string, hdr map[string]string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/webhook/inbound", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return resp.StatusCode, m
	}
	payload := `{"level":"error","category":"CI","action":"Deploy","message":"build failed","data":{"repo":"x"}}`

	// Token not configured -> disabled (and session auth is bypassed).
	if code, _ := post(payload, nil); code != 403 {
		t.Fatalf("disabled inbound = %d", code)
	}
	// Configure token.
	if err := s.cfgStore.Update(func(d map[string]any) error {
		sys := store.AsMap(d["system"])
		if sys == nil {
			sys = map[string]any{}
		}
		sys["webhook_inbound_token"] = "inb-tok"
		d["system"] = sys
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, _ := post(payload, nil); code != 401 {
		t.Fatalf("missing token = %d", code)
	}
	if code, _ := post(payload, map[string]string{"X-MMA-Token": "wrong"}); code != 401 {
		t.Fatalf("bad token = %d", code)
	}
	code, m := post(payload, map[string]string{"X-MMA-Token": "inb-tok"})
	if code != 200 || m["ok"] != true || m["id"] == "" {
		t.Fatalf("inbound ok = %d %v", code, m)
	}
	if code, _ := post(`{"message":"via bearer"}`, map[string]string{"Authorization": "Bearer inb-tok"}); code != 200 {
		t.Fatalf("bearer token = %d", code)
	}
	s.whMu.Lock()
	found := false
	for _, ev := range s.whRecent {
		if ev.Category == "ci" && ev.Action == "ci.deploy" && ev.Level == "error" && ev.Message == "build failed" && ev.Data["repo"] == "x" {
			found = true
		}
	}
	s.whMu.Unlock()
	if !found {
		t.Fatal("inbound event not in ring")
	}
	// Config payload masks the token.
	payloadCfg := s.systemConfigPayload()
	if payloadCfg["webhook_inbound_token_set"] != true {
		t.Fatal("webhook_inbound_token_set should be true")
	}
	if _, has := payloadCfg["webhook_inbound_token"]; has {
		t.Fatal("inbound token must not be echoed")
	}
}

func TestEmbyAccessErrorEvent(t *testing.T) {
	s := newAuthServer(t, t.TempDir())
	req := httptest.NewRequest(http.MethodGet, "/emby/Items/x/PlaybackInfo", nil)
	req.Header.Set("User-Agent", "EmbyClient/1.0")
	s.logEmbyAccess(req, 404, 3*time.Millisecond)
	s.whMu.Lock()
	n := len(s.whRecent)
	found := false
	for _, ev := range s.whRecent {
		if ev.Category == "emby" && ev.Action == "emby.access_error" && ev.Level == "warn" && strings.Contains(ev.Message, "PlaybackInfo") && strings.Contains(ev.Message, "404") {
			found = true
		}
	}
	s.whMu.Unlock()
	if !found {
		t.Fatal("emby 404 not emitted")
	}
	// 200 responses are not logged/emitted.
	s.logEmbyAccess(req, 200, time.Millisecond)
	s.whMu.Lock()
	if len(s.whRecent) != n {
		t.Fatalf("200 emitted event: %d -> %d", n, len(s.whRecent))
	}
	s.whMu.Unlock()
}

func TestWebhookLogFiltersAndRetry(t *testing.T) {
	rcv, cap := newWHReceiver()
	defer rcv.Close()
	s := newAuthServer(t, t.TempDir())
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	setWebhookCfg(t, s, true, true, []webhookEndpoint{{Name: "r1", URL: rcv.URL, Events: []string{"*"}, MinLevel: "info", Enabled: true}})

	// Two events delivered through the normal path -> 2 success rows.
	s.emit("error", "ci", "ci.deploy", "deploy broke", map[string]any{"job": 7})
	s.emit("info", "ci", "ci.build", "build ok", nil)
	deadline := time.Now().Add(3 * time.Second)
	for cap.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if cap.count() < 2 {
		t.Fatalf("receiver got %d events", cap.count())
	}
	// Wait for the delivery rows to be written.
	var rows []map[string]any
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rows, _ = queryMaps(s.auth.db, `select id,action,ok,payload from webhook_delivery order by id`)
		if len(rows) >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(rows) < 2 {
		t.Fatalf("delivery rows = %d", len(rows))
	}
	var deployRow map[string]any
	for _, rw := range rows {
		if store.PyStr(rw["action"]) == "ci.deploy" {
			deployRow = rw
		}
	}
	if deployRow == nil || !strings.Contains(store.PyStr(deployRow["payload"]), `"ci.deploy"`) || !strings.Contains(store.PyStr(deployRow["payload"]), `"job":7`) {
		t.Fatalf("payload not stored: %v", rows)
	}

	// Login for authenticated endpoints.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader(`{"user":"admin","pass":"secret-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cookies := resp.Cookies()
	get := func(path string) (int, map[string]any) {
		r, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		rs, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Body.Close()
		b, _ := io.ReadAll(rs.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return rs.StatusCode, m
	}
	_, all := get("/api/webhook/log")
	if int(all["total"].(float64)) < 2 {
		t.Fatalf("log total = %v", all["total"])
	}
	_, errs := get("/api/webhook/log?level=error")
	if int(errs["total"].(float64)) != 1 {
		t.Fatalf("level=error total = %v", errs["total"])
	}
	_, searched := get("/api/webhook/log?q=deploy+broke")
	if int(searched["total"].(float64)) != 1 {
		t.Fatalf("q search total = %v", searched["total"])
	}
	_, none := get("/api/webhook/log?q=%25_no_match")
	if int(none["total"].(float64)) != 0 {
		t.Fatalf("wildcard q should be literal: %v", none["total"])
	}
	_, evf := get("/api/webhook/events?level=error&q=deploy")
	if len(evf["events"].([]any)) != 1 {
		t.Fatalf("events filter = %v", evf["events"])
	}

	// Retry the first row: receiver should get the original payload again with a new delivery id.
	before := cap.count()
	body, _ := json.Marshal(map[string]any{"id": deployRow["id"]})
	r2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/webhook/retry", strings.NewReader(string(body)))
	r2.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		r2.AddCookie(c)
	}
	rs2, err := http.DefaultClient.Do(r2)
	if err != nil {
		t.Fatal(err)
	}
	defer rs2.Body.Close()
	b2, _ := io.ReadAll(rs2.Body)
	var ret map[string]any
	_ = json.Unmarshal(b2, &ret)
	if rs2.StatusCode != 200 || ret["ok"] != true {
		t.Fatalf("retry resp = %d %s", rs2.StatusCode, b2)
	}
	deadline = time.Now().Add(2 * time.Second)
	for cap.count() == before && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if cap.count() != before+1 {
		t.Fatalf("receiver count after retry = %d (before %d)", cap.count(), before)
	}
	payload, _ := cap.last()
	var got webhookEvent
	_ = json.Unmarshal(payload, &got)
	if got.Action != "ci.deploy" || got.Message != "deploy broke" || got.Data["job"] != float64(7) {
		t.Fatalf("retried event = %+v", got)
	}
	// Unknown id -> 404.
	r3, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/webhook/retry", strings.NewReader(`{"id":999999}`))
	r3.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		r3.AddCookie(c)
	}
	rs3, _ := http.DefaultClient.Do(r3)
	rs3.Body.Close()
	if rs3.StatusCode != 404 {
		t.Fatalf("unknown id status = %d", rs3.StatusCode)
	}
}

func TestWebhookSilenceWindow(t *testing.T) {
	s := newAuthServer(t, t.TempDir())
	setSilence := func(v string) {
		if err := s.cfgStore.Update(func(d map[string]any) error {
			sys := store.AsMap(d["system"])
			if sys == nil {
				sys = map[string]any{}
			}
			sys["webhook_silence_sec"] = v
			d["system"] = sys
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	ringLen := func() int {
		s.whMu.Lock()
		defer s.whMu.Unlock()
		return len(s.whRecent)
	}
	setSilence("60")
	base := ringLen()
	s.emit("warn", "emby", "emby.access_error", "same message", nil)
	s.emit("warn", "emby", "emby.access_error", "same message", nil)
	s.emit("warn", "emby", "emby.access_error", "same message", nil)
	if got := ringLen() - base; got != 1 {
		t.Fatalf("suppressed emits added %d ring entries, want 1", got)
	}
	setSilence("0")
	base = ringLen()
	s.emit("warn", "emby", "emby.access_error", "same message", nil)
	s.emit("warn", "emby", "emby.access_error", "same message", nil)
	if got := ringLen() - base; got != 2 {
		t.Fatalf("silence=0 should add 2 entries, got %d", got)
	}
}

func TestWebhookInboundTokenClear(t *testing.T) {
	s := newAuthServer(t, t.TempDir())
	if err := s.cfgStore.Update(func(d map[string]any) error {
		sys := store.AsMap(d["system"])
		if sys == nil {
			sys = map[string]any{}
		}
		sys["webhook_inbound_token"] = "tok123"
		d["system"] = sys
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader(`{"user":"admin","pass":"secret-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cookies := resp.Cookies()
	post := func(body string) int {
		r, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/system-config", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		rs, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		rs.Body.Close()
		return rs.StatusCode
	}
	// Empty token keeps the existing value.
	if code := post(`{"webhook_inbound_token":""}`); code != 200 {
		t.Fatalf("empty token post = %d", code)
	}
	if s.systemConfigPayload()["webhook_inbound_token_set"] != true {
		t.Fatal("empty value must not clear token")
	}
	if code := post(`{"webhook_inbound_token_clear":"1"}`); code != 200 {
		t.Fatalf("clear post = %d", code)
	}
	if s.systemConfigPayload()["webhook_inbound_token_set"] != false {
		t.Fatal("clear flag did not clear token")
	}
}

func TestWebhookRetryBatchAndCSVExport(t *testing.T) {
	rcv, cap := newWHReceiver()
	defer rcv.Close()
	s := newAuthServer(t, t.TempDir())
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	setWebhookCfg(t, s, true, true, []webhookEndpoint{{Name: "r1", URL: rcv.URL, Events: []string{"*"}, MinLevel: "info", Enabled: true}})
	// Seed two failed delivery rows pointing at the live receiver.
	s.webhookRecord(webhookEvent{ID: newEventID(), TS: time.Now().Unix(), Level: "error", Category: "ci", Action: "ci.one", Message: "first", Server: "MMA"}, "r1", rcv.URL, false, 500, "http 500", 3, 2)
	s.webhookRecord(webhookEvent{ID: newEventID(), TS: time.Now().Unix(), Level: "error", Category: "ci", Action: "ci.two", Message: "second", Server: "MMA"}, "r1", rcv.URL, false, 500, "http 500", 3, 2)

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/login", strings.NewReader(`{"user":"admin","pass":"secret-pass"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	cookies := resp.Cookies()
	do := func(method, path, body string) (int, string) {
		r, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		rs, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Body.Close()
		b, _ := io.ReadAll(rs.Body)
		return rs.StatusCode, string(b)
	}
	code, out := do(http.MethodPost, "/api/webhook/retry", `{"failed":true,"limit":10}`)
	var ret map[string]any
	_ = json.Unmarshal([]byte(out), &ret)
	if code != 200 || ret["tried"] != float64(2) || ret["succeeded"] != float64(2) {
		t.Fatalf("batch retry = %d %s", code, out)
	}
	deadline := time.Now().Add(2 * time.Second)
	for cap.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if cap.count() < 2 {
		t.Fatalf("receiver got %d events after batch retry", cap.count())
	}
	code, csvBody := do(http.MethodGet, "/api/webhook/log?format=csv", "")
	if code != 200 || !strings.Contains(csvBody, "id,ts,time,event_id,action") || !strings.Contains(csvBody, "ci.one") {
		t.Fatalf("csv export = %d %s", code, csvBody[:min(len(csvBody), 200)])
	}
}

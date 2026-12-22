package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mma/internal/store"
	"net/http"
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
	v := strings.ToLower(strings.TrimSpace(store.PyStr(m["webhook_enabled"])))
	sysEnabled := v == "1" || v == "true" || v == "on"
	pv := strings.ToLower(strings.TrimSpace(store.PyStr(m["webhook_allow_private"])))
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
			Name:     strings.TrimSpace(store.PyStr(mm["name"])),
			URL:      strings.TrimSpace(store.PyStr(mm["url"])),
			Secret:   strings.TrimSpace(store.PyStr(mm["secret"])),
			MinLevel: strings.ToLower(strings.TrimSpace(store.PyStr(mm["min_level"]))),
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
				if p := strings.TrimSpace(store.PyStr(e)); p != "" {
					ep.Events = append(ep.Events, p)
				}
			}
		} else if str := strings.TrimSpace(store.PyStr(mm["events"])); str != "" {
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

package server

import (
	"mma/internal/store"
	"mma/internal/webhook"
	"net/http"
	"strings"
)

// ---- Webhook / event stream ----
//
// emit() is the single entry point for operational events (errors and notable
// actions). Events are kept in a small in-memory ring for the admin UI, pushed
// to /api/events SSE clients, and delivered to configured webhook endpoints
// asynchronously with HMAC signing and retries.

type webhookEvent = webhook.Event

type webhookEndpoint = webhook.Endpoint

type webhookResult = webhook.Result

var webhookRetryDelays = webhook.RetryDelays

// newWebhookClient builds the per-server webhook HTTP client.
func newWebhookClient() *http.Client { return webhook.NewClient() }

func webhookLevelRank(level string) int { return webhook.LevelRank(level) }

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
	raw := s.cfgStore.Load()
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

// parseYAMLWebhookList parses webhook endpoints declared in mma.yaml.
func parseYAMLWebhookList(list []any) []webhookEndpoint { return webhook.ParseYAMLList(list) }

func parseWebhookEndpoints(v any) []webhookEndpoint { return webhook.ParseEndpoints(v) }

func webhookEndpointMatches(ep webhookEndpoint, level, category, action string) bool {
	return webhook.EndpointMatches(ep, level, category, action)
}

func webhookAnyMatch(eps []webhookEndpoint, level, category, action string) bool {
	return webhook.AnyMatch(eps, level, category, action)
}

func newEventID() string { return webhook.NewEventID() }

// emit records an event for the recent-events ring, SSE clients and webhooks.

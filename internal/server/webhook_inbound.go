package server

import (
	"crypto/subtle"
	"encoding/json"
	"mma/internal/store"
	"net/http"
	"strings"
)

// handleWebhookInbound accepts external events into the same event stream.
// It is exempt from session auth and instead requires the configured
// webhook_inbound_token (X-MMA-Token header, Authorization: Bearer, or ?token=).
func (s *Server) handleWebhookInbound(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	token := strings.TrimSpace(store.PyStr(s.sysCfgSnapshot()["webhook_inbound_token"]))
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

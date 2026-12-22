package webhook

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mma/internal/store"
)

// Event is one operational event emitted by the server.
type Event struct {
	ID       string         `json:"id"`
	TS       int64          `json:"ts"`
	Level    string         `json:"level"`
	Category string         `json:"category"`
	Action   string         `json:"action"`
	Message  string         `json:"message"`
	Data     map[string]any `json:"data,omitempty"`
	Server   string         `json:"server"`
}

// Endpoint is one webhook subscriber.
type Endpoint struct {
	Name     string   `json:"name"`
	URL      string   `json:"url"`
	Secret   string   `json:"secret"`
	Events   []string `json:"events"`
	MinLevel string   `json:"min_level"`
	Enabled  bool     `json:"enabled"`
}

// Result is the delivery outcome for one endpoint.
type Result struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	OK       bool   `json:"ok"`
	Status   int    `json:"status"`
	Error    string `json:"error,omitempty"`
	Attempts int    `json:"attempts"`
	Duration int64  `json:"duration_ms"`
}

// RetryDelays are the waits between delivery attempts.
var RetryDelays = []time.Duration{2 * time.Second, 15 * time.Second, 60 * time.Second}

// NewClient builds the per-server webhook HTTP client.
func NewClient() *http.Client {
	return &http.Client{
		Timeout: 8 * time.Second,
		// Never follow redirects: a redirect could point at a private address and
		// bypass the URL validation done before the request.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// LevelRank maps a log level to a comparable severity rank.
func LevelRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "error", "critical", "fatal":
		return 3
	case "warn", "warning":
		return 2
	default:
		return 1
	}
}

// ParseYAMLList parses webhook endpoints declared in mma.yaml. Unlike the
// UI-managed JSON, `enabled` defaults to true when omitted.
func ParseYAMLList(list []any) []Endpoint {
	out := make([]Endpoint, 0, len(list))
	for i, item := range list {
		mm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		ep := Endpoint{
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

// ParseEndpoints parses UI-managed webhook endpoints (JSON string or slice).
func ParseEndpoints(v any) []Endpoint {
	var eps []Endpoint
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
	case []Endpoint:
		eps = x
	}
	out := make([]Endpoint, 0, len(eps))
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

// EndpointMatches reports whether an endpoint subscribes to the event.
func EndpointMatches(ep Endpoint, level, category, action string) bool {
	if !ep.Enabled {
		return false
	}
	if LevelRank(level) < LevelRank(ep.MinLevel) {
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

// AnyMatch reports whether any endpoint subscribes to the event.
func AnyMatch(eps []Endpoint, level, category, action string) bool {
	for _, ep := range eps {
		if EndpointMatches(ep, level, category, action) {
			return true
		}
	}
	return false
}

// NewEventID returns a unique event identifier.
func NewEventID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("evt_%d_%s", time.Now().Unix(), hex.EncodeToString(b[:]))
}

package webhook

import (
	"net/url"
	"strconv"
	"strings"
)

// LogFilterFromQuery parses the webhook log query params into a LogFilter.
// since/until are unix seconds; non-numeric or non-positive values are ignored.
func LogFilterFromQuery(q url.Values) LogFilter {
	f := LogFilter{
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

// EndpointPayloads returns endpoints with secrets masked for the system-config
// response; secret_set tells the UI a secret is stored.
func EndpointPayloads(eps []Endpoint) []map[string]any {
	out := make([]map[string]any, 0, len(eps))
	for _, ep := range eps {
		out = append(out, map[string]any{
			"name": ep.Name, "url": ep.URL, "events": ep.Events, "min_level": ep.MinLevel,
			"enabled": ep.Enabled, "secret_set": ep.Secret != "",
		})
	}
	return out
}

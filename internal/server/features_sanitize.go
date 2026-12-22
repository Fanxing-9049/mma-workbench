package server

import (
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"time"
)

// ---- MDC config.json (sanitized) ----

var secretKeyRe = regexp.MustCompile(`(?i)(key|token|secret|password|cookie)`)

func sanitize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			if secretKeyRe.MatchString(k) {
				switch vv.(type) {
				case map[string]any, []any:
					out[k] = sanitize(vv)
				default:
					if vv == nil || vv == "" {
						out[k] = vv
					} else {
						out[k] = "***"
					}
				}
				continue
			}
			out[k] = sanitize(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = sanitize(vv)
		}
		return out
	default:
		return v
	}
}

func (s *Server) loadMdcConfigSanitized() any {
	b, err := os.ReadFile(s.cfg.MdcConfig)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return sanitize(v)
}

// httpGet is a tiny helper shared by detection code.
func (s *Server) httpGet(url string, timeout time.Duration, hdr map[string]string) (*http.Response, error) {
	return s.doRequest("GET", url, nil, hdr, timeout)
}

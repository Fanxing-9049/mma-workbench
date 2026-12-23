package server

import (
	"encoding/json"
	"mma/internal/config"
	"net/http"
	"os"
	"time"
)

// ---- MDC config.json (sanitized) ----

func (s *Server) loadMdcConfigSanitized() any {
	b, err := os.ReadFile(s.cfgSnap().MdcConfig)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return config.SanitizeSecrets(v)
}

// httpGet is a tiny helper shared by detection code.
func (s *Server) httpGet(url string, timeout time.Duration, hdr map[string]string) (*http.Response, error) {
	return s.doRequest("GET", url, nil, hdr, timeout)
}

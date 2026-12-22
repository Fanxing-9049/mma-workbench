package config

import "regexp"

var SecretKeyRe = regexp.MustCompile(`(?i)(key|token|secret|password|cookie)`)

func SanitizeSecrets(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			if SecretKeyRe.MatchString(k) {
				switch vv.(type) {
				case map[string]any, []any:
					out[k] = SanitizeSecrets(vv)
				default:
					if vv == nil || vv == "" {
						out[k] = vv
					} else {
						out[k] = "***"
					}
				}
				continue
			}
			out[k] = SanitizeSecrets(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = SanitizeSecrets(vv)
		}
		return out
	default:
		return v
	}
}

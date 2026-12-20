package server

import (
	"net/http"
	"strconv"
	"strings"

	"mma/internal/auth"
)

// Login throttling lives in internal/auth.Limiter; the server only adapts
// requests, audit and HTTP responses.
func loginClientIP(r *http.Request) string { return auth.ClientIP(r) }

func loginKey(r *http.Request, username string) string { return auth.Key(r, username) }

func (s *Server) loginBlocked(r *http.Request, username string) (bool, int) {
	return s.loginLimit.Blocked(loginKey(r, username))
}

func (s *Server) loginFailed(r *http.Request, username string) {
	s.loginLimit.Failed(loginKey(r, username))
}

func (s *Server) loginSucceeded(r *http.Request, username string) {
	s.loginLimit.Succeeded(loginKey(r, username))
}

// writeLoginBlocked writes a 429 response with Retry-After and returns true.
func (s *Server) writeLoginBlocked(w http.ResponseWriter, r *http.Request, username string) bool {
	blocked, secs := s.loginBlocked(r, username)
	if !blocked {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	s.audit(r, nil, "login_blocked", "user", strings.TrimSpace(username), "too many failed attempts")
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "尝试次数过多，请稍后再试"})
	return true
}

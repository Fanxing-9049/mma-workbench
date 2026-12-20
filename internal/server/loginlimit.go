package server

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Login throttling: a small in-memory limiter keyed by client IP + username.
// It slows down password spraying/brute force on both the web and Emby login
// endpoints without adding any external dependency or persistent state.
const (
	loginMaxFails  = 8
	loginWindow    = 5 * time.Minute
	loginBlockTime = 5 * time.Minute
)

type loginAttempt struct {
	fails int
	first time.Time
	until time.Time
}

func loginClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil || host == "" {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	// Only trust X-Forwarded-For from a local reverse proxy; direct clients
	// cannot spoof the IP used for login throttling or audit logs.
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if first := strings.TrimSpace(strings.Split(xff, ",")[0]); first != "" {
				return first
			}
		}
		if rip := strings.TrimSpace(r.Header.Get("X-Real-IP")); rip != "" {
			return rip
		}
	}
	return host
}

func loginKey(r *http.Request, username string) string {
	return loginClientIP(r) + "|" + strings.ToLower(strings.TrimSpace(username))
}

// loginBlocked reports whether this IP+username pair is currently throttled.
func (s *Server) loginBlocked(r *http.Request, username string) (bool, int) {
	key := loginKey(r, username)
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	a := s.loginFails[key]
	if a == nil || a.until.IsZero() || !now.Before(a.until) {
		return false, 0
	}
	secs := int(time.Until(a.until).Seconds()) + 1
	if secs < 1 {
		secs = 1
	}
	return true, secs
}

func (s *Server) loginFailed(r *http.Request, username string) {
	key := loginKey(r, username)
	now := time.Now()
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	if s.loginFails == nil {
		s.loginFails = map[string]*loginAttempt{}
	}
	// Keep the map bounded when many random usernames are tried.
	if len(s.loginFails) > 2048 {
		for k, v := range s.loginFails {
			if v.until.IsZero() || now.After(v.until) {
				delete(s.loginFails, k)
			}
		}
	}
	a := s.loginFails[key]
	if a == nil || (!a.until.IsZero() && now.After(a.until)) || now.Sub(a.first) > loginWindow {
		a = &loginAttempt{first: now}
		s.loginFails[key] = a
	}
	a.fails++
	if a.fails >= loginMaxFails {
		a.until = now.Add(loginBlockTime)
	}
}

func (s *Server) loginSucceeded(r *http.Request, username string) {
	key := loginKey(r, username)
	s.loginMu.Lock()
	delete(s.loginFails, key)
	s.loginMu.Unlock()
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

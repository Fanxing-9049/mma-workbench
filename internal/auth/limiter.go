package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Login throttling: a small in-memory limiter keyed by client IP + username.
// It slows down password spraying/brute force on both the web and Emby login
// endpoints without adding any external dependency or persistent state.
const (
	LoginMaxFails  = 8
	LoginWindow    = 5 * time.Minute
	LoginBlockTime = 5 * time.Minute
)

type loginAttempt struct {
	fails int
	first time.Time
	until time.Time
}

// Limiter is safe for concurrent use; the zero value is ready to use.
type Limiter struct {
	mu    sync.Mutex
	fails map[string]*loginAttempt
}

// ClientIP returns the client address, trusting X-Forwarded-For / X-Real-IP
// only from a loopback reverse proxy so direct clients cannot spoof it.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil || host == "" {
		host = strings.TrimSpace(r.RemoteAddr)
	}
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

// Key builds the throttle key for a request + username.
func Key(r *http.Request, username string) string {
	return ClientIP(r) + "|" + strings.ToLower(strings.TrimSpace(username))
}

// Blocked reports whether key is currently throttled and for how many seconds.
func (l *Limiter) Blocked(key string) (bool, int) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.fails[key]
	if a == nil || a.until.IsZero() || !now.Before(a.until) {
		return false, 0
	}
	secs := int(time.Until(a.until).Seconds()) + 1
	if secs < 1 {
		secs = 1
	}
	return true, secs
}

// Failed records one failed attempt, blocking after LoginMaxFails.
func (l *Limiter) Failed(key string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		l.fails = map[string]*loginAttempt{}
	}
	// Keep the map bounded when many random usernames are tried.
	if len(l.fails) > 2048 {
		for k, v := range l.fails {
			if v.until.IsZero() || now.After(v.until) {
				delete(l.fails, k)
			}
		}
	}
	a := l.fails[key]
	if a == nil || (!a.until.IsZero() && now.After(a.until)) || now.Sub(a.first) > LoginWindow {
		a = &loginAttempt{first: now}
		l.fails[key] = a
	}
	a.fails++
	if a.fails >= LoginMaxFails {
		a.until = now.Add(LoginBlockTime)
	}
}

// Succeeded clears the failure counter for key.
func (l *Limiter) Succeeded(key string) {
	l.mu.Lock()
	delete(l.fails, key)
	l.mu.Unlock()
}

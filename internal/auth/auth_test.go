package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLimiterBlocksAfterMaxFails(t *testing.T) {
	var l Limiter
	key := "1.2.3.4|alice"
	for i := 0; i < LoginMaxFails; i++ {
		if blocked, _ := l.Blocked(key); blocked {
			t.Fatalf("blocked too early at %d", i)
		}
		l.Failed(key)
	}
	blocked, secs := l.Blocked(key)
	if !blocked || secs < 1 {
		t.Fatalf("expected blocked, got blocked=%v secs=%d", blocked, secs)
	}
	l.Succeeded(key)
	if blocked, _ := l.Blocked(key); blocked {
		t.Fatal("still blocked after Succeeded")
	}
}

func TestClientIPTrustsLoopbackProxyOnly(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	r.RemoteAddr = "203.0.113.9:1234"
	r.Header.Set("X-Forwarded-For", "9.9.9.9")
	if got := ClientIP(r); got != "203.0.113.9" {
		t.Fatalf("public client spoofed ip: %q", got)
	}
	r.RemoteAddr = "127.0.0.1:1234"
	if got := ClientIP(r); got != "9.9.9.9" {
		t.Fatalf("loopback proxy xff not honoured: %q", got)
	}
}

func TestTokenRoundTrip(t *testing.T) {
	tok, err := NewSessionToken()
	if err != nil || len(tok) != 64 {
		t.Fatalf("token=%q err=%v", tok, err)
	}
	if HashToken(tok) == tok || len(HashToken(tok)) != 64 {
		t.Fatal("unexpected hash")
	}
	_ = time.Second
}

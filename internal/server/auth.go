package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const authCookieName = "mma_session"

func (s *Server) sessionFile() string {
	if strings.TrimSpace(s.cfg.DataDir) == "" {
		return ""
	}
	return filepath.Join(s.cfg.DataDir, "mma_sessions.json")
}

func (s *Server) loadAuthSessions() {
	p := s.sessionFile()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var m map[string]int64
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return
	}
	now := time.Now().Unix()
	s.authMu.Lock()
	for k, exp := range m {
		if k != "" && exp > now {
			s.authSessions[k] = exp
		}
	}
	s.authMu.Unlock()
}

func (s *Server) saveAuthSessions() {
	p := s.sessionFile()
	if p == "" {
		return
	}
	s.authMu.Lock()
	cp := make(map[string]int64, len(s.authSessions))
	for k, v := range s.authSessions {
		cp[k] = v
	}
	s.authMu.Unlock()
	b, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return
	}
	if err := atomicWriteFile(p, b, 0o600); err != nil {
		warnf("[auth] save sessions failed: %v", err)
	}
}

func (s *Server) authEnabled() bool {
	return strings.TrimSpace(s.cfg.AuthUser) != "" && s.cfg.AuthPass != ""
}

func newSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Server) authSessionValid(r *http.Request) bool {
	c, err := r.Cookie(authCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	now := time.Now().Unix()
	s.authMu.Lock()
	exp, ok := s.authSessions[c.Value]
	if !ok {
		s.authMu.Unlock()
		return false
	}
	if exp < now {
		delete(s.authSessions, c.Value)
		s.authMu.Unlock()
		s.saveAuthSessions()
		return false
	}
	s.authMu.Unlock()
	return true
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeJSON(w, 413, map[string]any{"ok": false, "error": "too large"})
		return
	}
	var req struct {
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "bad request"})
		return
	}
	u := strings.TrimSpace(req.User)
	p := req.Pass
	au := strings.TrimSpace(s.cfg.AuthUser)
	ap := s.cfg.AuthPass
	ok := au != "" && ap != "" &&
		subtle.ConstantTimeCompare([]byte(u), []byte(au)) == 1 &&
		subtle.ConstantTimeCompare([]byte(p), []byte(ap)) == 1
	if !ok {
		time.Sleep(150 * time.Millisecond)
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "用户名或密码错误"})
		return
	}
	tok, err := newSessionToken()
	if err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": "session create failed"})
		return
	}
	s.authMu.Lock()
	s.authSessions[tok] = time.Now().Add(30 * 24 * time.Hour).Unix()
	s.authMu.Unlock()
	s.saveAuthSessions()
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
	})
	writeJSON(w, 200, map[string]any{"ok": true, "user": au})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if !s.authEnabled() {
		writeJSON(w, 200, map[string]any{"ok": true, "user": "", "auth": false})
		return
	}
	if !s.authSessionValid(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "user": strings.TrimSpace(s.cfg.AuthUser), "auth": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(authCookieName); err == nil && c.Value != "" {
		s.authMu.Lock()
		delete(s.authSessions, c.Value)
		s.authMu.Unlock()
		s.saveAuthSessions()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authEnabled() {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		switch {
		case p == "/healthz", p == "/api/login", p == "/api/me", p == "/api/logout":
			next.ServeHTTP(w, r)
			return
		case p == "/" || p == "/index.html":
			if !s.authSessionValid(r) {
				writeRaw(w, http.StatusOK, "text/html; charset=utf-8", []byte(loginPageHTML))
				return
			}
		case strings.HasPrefix(p, "/api/"):
			if !s.authSessionValid(r) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "unauthorized"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

const loginPageHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>MMA · 登录</title>
<style>
  *{box-sizing:border-box}
  body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#0f1115;color:#e8eaed;font:14px/1.5 -apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}
  .card{width:min(360px,92vw);background:#171a20;border:1px solid #282e38;border-radius:10px;padding:30px 28px;box-shadow:0 24px 70px rgba(0,0,0,.45)}
  .brand{color:#4c8dff;font-size:26px;font-weight:800;letter-spacing:.06em}
  .title{font-size:19px;font-weight:700;margin:10px 0 22px}
  label{display:block;color:#8f97a5;font-size:12px;margin:12px 0 6px}
  input{width:100%;height:40px;background:#0f1115;border:1px solid #2b323d;border-radius:7px;color:#e8eaed;padding:0 12px;font-size:14px;outline:none}
  input:focus{border-color:#4c8dff}
  button{width:100%;height:40px;margin-top:20px;border:0;border-radius:7px;background:#4c8dff;color:#fff;font-size:14px;font-weight:700;cursor:pointer}
  button:disabled{opacity:.6;cursor:default}
  .err{min-height:18px;color:#ff6b6b;font-size:12px;margin-top:12px}
</style>
</head>
<body>
<form class="card" id="f" autocomplete="off">
  <div class="brand">MMA</div>
  <div class="title">登录</div>
  <label for="u">用户名</label>
  <input id="u" name="user" type="text" autocomplete="username" spellcheck="false">
  <label for="p">密码</label>
  <input id="p" name="pass" type="password" autocomplete="current-password">
  <button type="submit" id="btn">登录</button>
  <div class="err" id="err"></div>
</form>
<script>
document.getElementById("f").addEventListener("submit", async function(e){
  e.preventDefault();
  var err = document.getElementById("err"), btn = document.getElementById("btn");
  err.textContent = ""; btn.disabled = true;
  try {
    var r = await fetch("/api/login", {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({user: document.getElementById("u").value.trim(), pass: document.getElementById("p").value})
    });
    var d = await r.json().catch(function(){ return {}; });
    if (!r.ok || !d.ok) throw new Error(d.error || "登录失败");
    location.reload();
  } catch (ex) {
    err.textContent = ex.message || "登录失败";
    btn.disabled = false;
  }
});
</script>
</body>
</html>`

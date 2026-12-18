package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newAuthServer(t *testing.T, dataDir string) *Server {
	t.Helper()
	cfg := Config{
		Version:      "1.0.0-go",
		Port:         0,
		Host:         "127.0.0.1",
		AppDir:       dataDir,
		DataDir:      dataDir,
		ConfigFile:   filepath.Join(dataDir, "mma.yaml"),
		ProgressFile: filepath.Join(dataDir, "progress.json"),
		ProxyAllow:   map[string]bool{},
		NoEmby:       true,
		AuthUser:     "admin",
		AuthPass:     "secret-pass",
	}
	s := New(cfg)
	t.Cleanup(s.Close)
	return s
}

func TestAuthLoginSessionPersistLogout(t *testing.T) {
	dir := t.TempDir()
	s := newAuthServer(t, dir)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	// unauthenticated API is rejected, root serves login page
	resp, err := http.Get(ts.URL + "/api/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth capabilities = %d", resp.StatusCode)
	}
	resp, err = http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	var rootBuf bytes.Buffer
	_, _ = rootBuf.ReadFrom(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(rootBuf.String(), "登录") {
		t.Fatalf("root login page status=%d body=%s", resp.StatusCode, rootBuf.String())
	}

	// wrong password
	body := []byte(`{"user":"admin","pass":"wrong"}`)
	resp, err = http.Post(ts.URL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad login = %d", resp.StatusCode)
	}

	// correct password
	body = []byte(`{"user":"admin","pass":"secret-pass"}`)
	resp, err = http.Post(ts.URL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var loginResp map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&loginResp)
	resp.Body.Close()
	if resp.StatusCode != 200 || loginResp["ok"] != true {
		t.Fatalf("login = %d %v", resp.StatusCode, loginResp)
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == authCookieName {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value == "" {
		t.Fatalf("missing session cookie")
	}
	sessPath := filepath.Join(dir, "mma_sessions.json")
	st, err := os.Stat(sessPath)
	if err != nil {
		t.Fatalf("session file: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("session file mode = %o", st.Mode().Perm())
	}

	// authenticated me + capabilities
	req, _ := http.NewRequest("GET", ts.URL+"/api/me", nil)
	req.AddCookie(cookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var me map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if resp.StatusCode != 200 || me["auth"] != true || me["user"] != "admin" {
		t.Fatalf("me = %d %v", resp.StatusCode, me)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/capabilities", nil)
	req.AddCookie(cookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("auth capabilities = %d", resp.StatusCode)
	}

	// restart: session must survive
	s2 := newAuthServer(t, dir)
	ts2 := httptest.NewServer(s2.Handler())
	defer ts2.Close()
	req, _ = http.NewRequest("GET", ts2.URL+"/api/me", nil)
	req.AddCookie(cookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("session after restart = %d", resp.StatusCode)
	}

	// logout invalidates
	req, _ = http.NewRequest("POST", ts2.URL+"/api/logout", nil)
	req.AddCookie(cookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("logout = %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("GET", ts2.URL+"/api/me", nil)
	req.AddCookie(cookie)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me after logout = %d", resp.StatusCode)
	}
}

func TestAuthDisabledAllowsAPI(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{
		Version: "1.0.0-go", Host: "127.0.0.1", DataDir: dir, AppDir: dir,
		ConfigFile: filepath.Join(dir, "mma.yaml"), ProgressFile: filepath.Join(dir, "progress.json"),
		ProxyAllow: map[string]bool{}, NoEmby: true,
	}
	s := New(cfg)
	defer s.Close()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	var me map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&me)
	resp.Body.Close()
	if resp.StatusCode != 200 || me["auth"] != false {
		t.Fatalf("disabled me = %d %v", resp.StatusCode, me)
	}
	resp, err = http.Get(ts.URL + "/api/capabilities")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("disabled capabilities = %d", resp.StatusCode)
	}
}

func TestConfigStoreYAML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mma.yaml")
	if err := os.WriteFile(p, []byte("server:\n  port: \"9212\"\nfeatures: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cs := &configStore{path: p}
	if err := cs.update(func(d map[string]any) error {
		d["libraries"] = []map[string]any{{"name": "A", "source": "folder", "path": "/av1/A"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "libraries:") || !strings.Contains(string(b), "name: A") {
		t.Fatalf("yaml not written: %s", b)
	}
	got := cs.load()
	if arr, ok := got["libraries"].([]any); !ok || len(arr) != 1 {
		t.Fatalf("reload libraries = %#v", got["libraries"])
	}
	if port := asMap(got["server"])["port"]; port != "9212" {
		t.Fatalf("port after roundtrip = %#v", port)
	}
}

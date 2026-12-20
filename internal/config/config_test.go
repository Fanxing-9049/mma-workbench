package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadYAMLAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mma.yaml")
	yamlText := `server:
  host: 127.0.0.1
  port: "9301"
storage:
  data_dir: data
paths:
  path_map:
    /av1/: media/lib
auth:
  user: alice
  pass: from-yaml
integrations:
  emby:
    url: http://emby.example:8096
    db: emby/library.db
catalog:
  enabled: true
  watch: false
libraries:
  - name: 电影
    source: folder
    path: media/lib/movies
`
	if err := os.WriteFile(cfgPath, []byte(yamlText), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MMA_PORT", "9302")
	t.Setenv("MMA_AUTH_PASS", "from-env")

	f, gotPath, err := Load(Options{Path: cfgPath, Cwd: dir, AppDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != cfgPath {
		t.Fatalf("config path = %q, want %q", gotPath, cfgPath)
	}
	if PortInt(f.Server.Port, 0) != 9302 {
		t.Fatalf("port = %q, want env override 9302", f.Server.Port)
	}
	if f.Storage.DataDir != filepath.Join(dir, "data") {
		t.Fatalf("data_dir = %q", f.Storage.DataDir)
	}
	if f.Storage.Progress != filepath.Join(dir, "data", "progress.json") {
		t.Fatalf("progress = %q", f.Storage.Progress)
	}
	if got := f.Paths.PathMap["/av1/"]; got != filepath.Join(dir, "media/lib") {
		t.Fatalf("path_map = %q", got)
	}
	if f.Auth.User != "alice" || f.Auth.Pass != "from-env" {
		t.Fatalf("auth = %q/%q", f.Auth.User, f.Auth.Pass)
	}
	if f.Integrations.Emby.DB != filepath.Join(dir, "emby/library.db") {
		t.Fatalf("emby db = %q", f.Integrations.Emby.DB)
	}
	if f.Catalog.Watch {
		t.Fatalf("catalog.watch should be false")
	}
	if len(f.Libraries) != 1 || f.Libraries[0].Path != filepath.Join(dir, "media/lib/movies") {
		t.Fatalf("libraries = %+v", f.Libraries)
	}
}

func TestLoadExplicitMissing(t *testing.T) {
	_, _, err := Load(Options{Path: filepath.Join(t.TempDir(), "nope.yaml")})
	if err == nil || !strings.Contains(err.Error(), "配置文件不存在") {
		t.Fatalf("err = %v", err)
	}
}

func TestInitSampleNoOverwrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "conf", "mma.yaml")
	if err := InitSample(p); err != nil {
		t.Fatal(err)
	}
	if err := InitSample(p); err == nil {
		t.Fatalf("second InitSample should fail")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "auth:") || !strings.Contains(string(b), "libraries: []") {
		t.Fatalf("unexpected sample: %s", b)
	}
}

func TestDefaultsAreSanitized(t *testing.T) {
	f := Default()
	blob := f.Server.Host + string(f.Server.Port) + f.Storage.DataDir +
		f.Integrations.Emby.URL + f.Integrations.Emby.DB + f.Integrations.Emby.MediaHost +
		f.Integrations.Mdc.API + f.Integrations.Mdc.DB + f.Integrations.Ps.DB
	for _, bad := range []string{"/vol1", "172.21.0.2", "192.168.1.2"} {
		if strings.Contains(blob, bad) {
			t.Fatalf("default config leaked %q: %q", bad, blob)
		}
	}
}

func TestLoadDefaultsStateDBAndRejectsSharedFile(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mma.yaml")
	if err := os.WriteFile(cfgPath, []byte("storage:\n  data_dir: data\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _, err := Load(Options{Path: cfgPath, Cwd: dir, AppDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "data", "mma_state.db")
	if f.Storage.StateDB != want {
		t.Fatalf("state_db = %q, want %q", f.Storage.StateDB, want)
	}
	if f.Storage.StateDB == f.Storage.CatalogDB {
		t.Fatalf("state_db must not equal catalog_db: %q", f.Storage.StateDB)
	}
}

func TestValidateRejectsBadPortAndSharedDB(t *testing.T) {
	f := Default()
	f.Server.Port = "70000"
	if err := f.Validate(); err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("bad port err = %v", err)
	}
	f = Default()
	f.Storage.DataDir = "/tmp/mma-test"
	f.Storage.CatalogDB = "/tmp/mma-test/x.db"
	f.Storage.StateDB = "/tmp/mma-test/x.db"
	if err := f.Validate(); err == nil || !strings.Contains(err.Error(), "state_db") {
		t.Fatalf("shared db err = %v", err)
	}
	f.Storage.StateDB = "/tmp/mma-test/state.db"
	if err := f.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

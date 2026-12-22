package libcfg

import (
	"mma/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestHostPathAndDisplayToHost(t *testing.T) {
	cfg := config.Config{
		PathMap: []config.PathMapEntry{{Container: "/av1", Host: "/data/av1"}},
	}
	svc := NewService(func() config.Config { return cfg }, config.NewStore(""))
	if got := svc.HostPath("/av1/a/b.mp4"); got != "/data/av1/a/b.mp4" {
		t.Fatalf("HostPath=%q", got)
	}
	if got := svc.HostPath("/av1/../../etc/passwd"); got != "" {
		t.Fatalf("traversal HostPath=%q", got)
	}
	if got := svc.ResolveHostPath("/vol1/x"); got != "/vol1/x" {
		t.Fatalf("ResolveHostPath passthrough=%q", got)
	}
	if _, host, ok := svc.DisplayToHost("/av1"); !ok || host != "/data/av1" {
		t.Fatalf("DisplayToHost host=%q ok=%v", host, ok)
	}
}

func TestCleanLibAndGetLibraries(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{EmbyMediaPrefix: "/Media/115/", EmbyMediaHost: root}
	store := config.NewStore(filepath.Join(root, "cfg.json"))
	svc := NewService(func() config.Config { return cfg }, store)
	lib, ok := svc.CleanLib(map[string]any{"name": "测试库", "source": "folder", "path": root})
	if !ok || lib.Name != "测试库" || lib.Source != "folder" {
		t.Fatalf("CleanLib=%+v ok=%v", lib, ok)
	}
	if _, ok := svc.CleanLib(map[string]any{"name": "", "path": root}); ok {
		t.Fatal("empty name accepted")
	}
	if !svc.SaveLibraries([]config.Library{lib}) {
		t.Fatal("SaveLibraries failed")
	}
	libs := svc.GetLibraries()
	if len(libs) != 1 || libs[0].Name != "测试库" {
		t.Fatalf("GetLibraries=%+v", libs)
	}
	if got := svc.LibOfPath(filepath.Join(root, "a.mp4"), libs); got != "测试库" {
		t.Fatalf("LibOfPath=%q", got)
	}
	_ = os.RemoveAll(root)
}

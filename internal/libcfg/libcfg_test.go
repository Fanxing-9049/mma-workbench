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

func TestParseLibraries(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{EmbyMediaPrefix: "/Media/115/", EmbyMediaHost: root}
	svc := NewService(func() config.Config { return cfg }, config.NewStore(filepath.Join(root, "cfg.json")))
	if _, msg := svc.ParseLibraries("nope"); msg != "bad libraries" {
		t.Fatalf("bad type msg=%q", msg)
	}
	libs, msg := svc.ParseLibraries([]any{map[string]any{"name": "A", "source": "folder", "path": root}})
	if msg != "" || len(libs) != 1 || libs[0].Name != "A" {
		t.Fatalf("ok case libs=%+v msg=%q", libs, msg)
	}
	if _, msg := svc.ParseLibraries([]any{
		map[string]any{"name": "A", "source": "folder", "path": root},
		map[string]any{"name": "A", "source": "folder", "path": root},
	}); msg != "duplicate name: A" {
		t.Fatalf("dup msg=%q", msg)
	}
	if _, msg := svc.ParseLibraries([]any{map[string]any{"name": "B", "source": "folder", "path": filepath.Join(root, "missing")}}); msg == "" {
		t.Fatal("missing path accepted")
	}
	if _, msg := svc.ParseLibraries([]any{map[string]any{"name": "", "source": "folder", "path": root}}); msg == "" {
		t.Fatal("empty name accepted")
	}
}

func TestBuildItemsWhere(t *testing.T) {
	root := t.TempDir()
	svc := NewService(func() config.Config { return config.Config{} }, config.NewStore(filepath.Join(root, "cfg.json")))
	elibs := []config.Library{
		{Name: "库A", Path: "/Media/115/A/"},
		{Name: "库B", Path: "/Media/115/B"},
	}
	w, args, bad := svc.BuildItemsWhere(elibs, "", "1=1", "")
	if bad || w != "(Path like ? or Path like ?) and 1=1" && w != "type=5 and (Path like ? or Path like ?) and 1=1" {
		t.Fatalf("where=%q args=%v bad=%v", w, args, bad)
	}
	if len(args) != 2 || args[0] != "/Media/115/A/%" || args[1] != "/Media/115/B/%" {
		t.Fatalf("args=%v", args)
	}
	w, args, bad = svc.BuildItemsWhere(elibs, "库B", "1=1", " 50%_ ")
	if bad || len(args) != 5 {
		t.Fatalf("lib+term where=%q args=%v bad=%v", w, args, bad)
	}
	if w != "type=5 and (Path like ? or Path like ?) and 1=1 and Path like ? and (Name like ? or Path like ?)" {
		t.Fatalf("lib+term where=%q", w)
	}
	if args[2] != "/Media/115/B/%" || args[3] != "% 50 %" || args[4] != "% 50 %" {
		t.Fatalf("lib+term args=%v", args)
	}
	if _, _, bad := svc.BuildItemsWhere(elibs, "不存在", "1=1", ""); !bad {
		t.Fatal("unknown lib should be badLib")
	}
	// No emby-page libs -> lw "0".
	w, args, bad = svc.BuildItemsWhere(nil, "", "1=1", "")
	if bad || len(args) != 0 || w != "type=5 and 0 and 1=1" {
		t.Fatalf("no libs where=%q args=%v bad=%v", w, args, bad)
	}
}

func TestContainerPath(t *testing.T) {
	s := NewService(func() config.Config {
		return config.Config{PathMap: []config.PathMapEntry{{Container: "/av1/", Host: "/vol1/1000/媒体库/115/"}}}
	}, nil)
	if got := s.ContainerPath("/vol1/1000/媒体库/115/R+18/JAV/A/x.mp4"); got != "/av1/R+18/JAV/A/x.mp4" {
		t.Fatalf("ContainerPath = %q", got)
	}
	if got := s.ContainerPath("/other/x.mp4"); got != "" {
		t.Fatalf("ContainerPath unmatched = %q", got)
	}
}

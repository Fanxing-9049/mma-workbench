package folder

import (
	"mma/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestScanAndLookup(t *testing.T) {
	root := t.TempDir()
	show := filepath.Join(root, "ShowA")
	if err := os.MkdirAll(show, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"ShowA.mp4", "ShowA.1080p.mkv", "ShowA.strm", "tvshow.nfo"} {
		if err := os.WriteFile(filepath.Join(show, f), []byte("<title>Show A</title>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := NewService(Deps{
		Libraries: func() []config.Library {
			return []config.Library{{Name: "L", Source: "folder", Path: root}}
		},
		ResolveHostPath: func(p string) string { return p },
		Progress:        func(k, v string) int64 { return 0 },
		EmbyMediaHost:   func() string { return "" },
	})
	lib, ok := svc.LibByName("L")
	if !ok || lib.Source != "folder" {
		t.Fatalf("lib=%+v ok=%v", lib, ok)
	}
	res := svc.ScanLibrary(lib, 10)
	items, _ := res["items"].([]Item)
	if len(items) != 1 {
		t.Fatalf("items=%d res=%v", len(items), res)
	}
	if items[0].Name == "" || items[0].Path == "" {
		t.Fatalf("item=%+v", items[0])
	}
	_, _, all, idx, it, ok := svc.LibLookup("L", items[0].Rel)
	if !ok || idx != 0 || it == nil || len(all) != 1 {
		t.Fatalf("lookup ok=%v idx=%d", ok, idx)
	}
	vers := svc.ItemVersions(it)
	if len(vers) == 0 {
		t.Fatalf("versions empty")
	}
	cur := 0
	for _, v := range vers {
		if v["current"].(bool) {
			cur++
		}
	}
	if cur != 1 {
		t.Fatalf("current count=%d", cur)
	}
	if !svc.AllowedMediaFile(filepath.Join(show, "ShowA.mp4")) {
		t.Fatalf("allowedMediaFile rejected library file")
	}
	if svc.AllowedMediaFile("/etc/passwd") {
		t.Fatalf("allowedMediaFile accepted outside file")
	}
}

package watch

import (
	"os"
	"path/filepath"
	"testing"

	"mma/internal/config"
)

func TestTargetsCoalesceAndIgnore(t *testing.T) {
	root := t.TempDir()
	show := filepath.Join(root, "剧集A")
	if err := os.MkdirAll(show, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"S01E01.mp4", "S01E02.mkv", "poster.jpg", "S01E01.zh.srt", "tvshow.nfo"} {
		if err := os.WriteFile(filepath.Join(show, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(show, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := Deps{
		Libraries:       func() []config.Library { return []config.Library{{Name: "lib", Path: root}} },
		ResolveHostPath: func(p string) string { return p },
		IsExtraDir:      func(n string) bool { return n == "@eaDir" },
		IsSubtitle: func(n string) bool {
			for _, ext := range []string{".srt", ".ass", ".vtt"} {
				if len(n) > len(ext) && n[len(n)-len(ext):] == ext {
					return true
				}
			}
			return false
		},
	}
	s := New(d, false)
	got := s.Targets([]string{
		filepath.Join(show, "S01E01.mp4"), filepath.Join(show, "poster.jpg"),
		filepath.Join(show, "tvshow.nfo"), filepath.Join(show, "S01E01.zh.srt"),
	})
	if len(got) != 1 || got[0] != show {
		t.Fatalf("Targets = %#v", got)
	}
	if got := s.Targets([]string{filepath.Join(show, "notes.txt")}); len(got) != 0 {
		t.Fatalf("non-media produced %#v", got)
	}
	if got := s.Targets([]string{filepath.Join(t.TempDir(), "x.mp4")}); len(got) != 0 {
		t.Fatalf("outside produced %#v", got)
	}
	if s.Enabled() || s.Running() {
		t.Fatal("fresh service must be disabled/stopped")
	}
	st := s.Status()
	if st["enabled"] != false || st["configured"] != false {
		t.Fatalf("status = %#v", st)
	}
}

func TestProcessPathsCallsScanDir(t *testing.T) {
	root := t.TempDir()
	show := filepath.Join(root, "show")
	if err := os.MkdirAll(show, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(show, "a.mp4")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	s := New(Deps{
		Libraries:       func() []config.Library { return []config.Library{{Name: "lib", Path: root}} },
		ResolveHostPath: func(p string) string { return p },
		ScanDir:         func(_ config.Library, dir string) { got = append(got, dir) },
		IsExtraDir:      func(string) bool { return false },
		IsSubtitle:      func(string) bool { return false },
	}, true)
	s.ProcessPaths([]string{f, f})
	if len(got) != 1 || got[0] != show {
		t.Fatalf("scanned = %#v", got)
	}
}

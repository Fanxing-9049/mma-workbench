package catalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVersionTagAndNum(t *testing.T) {
	f := map[string]any{"rel_path": "剧集/S01E01-1080p中字.mp4"}
	if got := VersionTag(f); got != "1080p · 中字" {
		t.Fatalf("VersionTag = %q", got)
	}
	if got := VersionTag(map[string]any{"rel_path": "x.mp4", "version_label": "导演剪辑"}); got != "导演剪辑" {
		t.Fatalf("VersionTag label = %q", got)
	}
	if got := VersionNum(map[string]any{"rel_path": "ABC-02.mp4"}, "ABC-01"); got != "ABC-02" {
		t.Fatalf("VersionNum = %q", got)
	}
	if got := VersionNum(map[string]any{"rel_path": "abc/x.mp4"}, "ABC-01"); got != "ABC-01" {
		t.Fatalf("VersionNum fallback = %q", got)
	}
}

func TestFileLabelAndSort(t *testing.T) {
	if got := FileLabel(map[string]any{"rel_path": "S01E03.mkv"}, true); got != "第3集" {
		t.Fatalf("FileLabel = %q", got)
	}
	if got := FileLabel(map[string]any{"rel_path": "S02E03.mkv"}, true); got != "S02E03" {
		t.Fatalf("FileLabel s2 = %q", got)
	}
	if got := FileLabel(map[string]any{"rel_path": "x.mkv"}, false); got != "默认" {
		t.Fatalf("FileLabel default = %q", got)
	}
	files := []map[string]any{
		{"rel_path": "S01E03.mkv"},
		{"rel_path": "S01E01.mkv"},
		{"rel_path": "S01E02.mkv"},
	}
	if !SortEpisodeFiles(files) {
		t.Fatal("expected episode mode")
	}
	if files[0]["rel_path"] != "S01E01.mkv" || files[2]["rel_path"] != "S01E03.mkv" {
		t.Fatalf("sorted = %#v", files)
	}
	if SortEpisodeFiles([]map[string]any{{"rel_path": "a.mp4"}, {"rel_path": "b.mp4"}}) {
		t.Fatal("plain files should not be episode mode")
	}
}

func TestVersionUserStateAndPreferPoster(t *testing.T) {
	v := map[string]any{}
	VersionUserState(v, 9, map[string]any{"favorite": int64(1), "played": int64(0)}, map[string]any{"position_ms": int64(50), "duration_ms": int64(100)})
	if v["file_id"] != int64(9) || v["favorite"] != true || v["played"] != false || v["progress_pct"] != int64(50) {
		t.Fatalf("state = %#v", v)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x-poster.jpg"), []byte("p"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(PreferPosterPath(filepath.Join(dir, "x-fanart.jpg"))); got != "x-poster.jpg" {
		t.Fatalf("PreferPosterPath = %q", got)
	}
	if got := PreferPosterPath("/no/such/file.jpg"); got != "/no/such/file.jpg" {
		t.Fatalf("PreferPosterPath passthrough = %q", got)
	}
}

func TestPartInfoAndMultiPartEpisodeMode(t *testing.T) {
	cases := map[string]int{
		"Couture 5 cd1.strm": 1,
		"Couture 5 CD2.mkv":  2,
		"Movie Part 3.mp4":   3,
		"Movie.disc 4.mkv":   4,
		"Movie pt5.mp4":      5,
	}
	for name, want := range cases {
		if n, ok := PartInfo(name); !ok || n != want {
			t.Fatalf("PartInfo(%q) = %d,%v want %d", name, n, ok, want)
		}
	}
	for _, name := range []string{"Couture 5.strm", "Movie 4K.mp4", "S01E01.mkv", "update.mp4"} {
		if n, ok := PartInfo(name); ok {
			t.Fatalf("PartInfo(%q) unexpectedly matched %d", name, n)
		}
	}
	files := []map[string]any{
		{"rel_path": "Couture 5 cd5.strm"},
		{"rel_path": "Couture 5 cd1.strm"},
		{"rel_path": "Couture 5 cd3.strm"},
		{"rel_path": "Couture 5 cd2.strm"},
		{"rel_path": "Couture 5 cd4.strm"},
	}
	if SortEpisodeFiles(files) {
		t.Fatal("multi-part movie must not use episode mode")
	}
	for i, f := range files {
		wantPath := "Couture 5 cd" + string(rune('1'+i)) + ".strm"
		if f["rel_path"] != wantPath {
			t.Fatalf("order[%d]=%v", i, f["rel_path"])
		}
		wantLabel := "cd" + string(rune('1'+i))
		if lab := FileLabel(f, false); lab != wantLabel {
			t.Fatalf("label[%d]=%q want %q", i, lab, wantLabel)
		}
		if lab := FileLabel(f, true); lab != wantLabel {
			t.Fatalf("label episode-mode[%d]=%q want %q", i, lab, wantLabel)
		}
	}
	// Mixed part + non-part files stay in version mode.
	if SortEpisodeFiles([]map[string]any{{"rel_path": "x cd1.mkv"}, {"rel_path": "x 4k.mkv"}}) {
		t.Fatal("mixed files should not be episode mode")
	}
	// Duplicate part numbers stay in version mode.
	if SortEpisodeFiles([]map[string]any{{"rel_path": "x cd1.mkv"}, {"rel_path": "y cd1.mkv"}}) {
		t.Fatal("duplicate part numbers should not be episode mode")
	}
}

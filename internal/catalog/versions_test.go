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

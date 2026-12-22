package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArtworkRows(t *testing.T) {
	dir := t.TempDir()
	show := filepath.Join(dir, "Show")
	season := filepath.Join(show, "Season 1")
	_ = os.MkdirAll(season, 0o755)
	poster := filepath.Join(show, "poster.jpg")
	backdrop := filepath.Join(show, "fanart.jpg")
	_ = os.WriteFile(poster, []byte("p"), 0o644)
	_ = os.WriteFile(backdrop, []byte("b"), 0o644)
	rows := ArtworkRows(season, poster, backdrop)
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].Kind != "poster" || rows[0].RelPath != "../poster.jpg" || rows[0].Mtime == 0 {
		t.Fatalf("poster row=%+v", rows[0])
	}
	if rows[1].Kind != "backdrop" || rows[1].RelPath != "../fanart.jpg" {
		t.Fatalf("backdrop row=%+v", rows[1])
	}
	if got := ArtworkRows(season, "", ""); len(got) != 0 {
		t.Fatalf("empty rows=%+v", got)
	}
	// Path outside folder tree falls back to base name when Rel fails? Rel rarely
	// fails; verify missing file still yields a row with zero mtime.
	if rows := ArtworkRows(season, filepath.Join(show, "missing.jpg"), ""); len(rows) != 1 || rows[0].Mtime != 0 {
		t.Fatalf("missing rows=%+v", rows)
	}
}

func TestSubtitleRowsAndStaleFiles(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "S01E01.chs.srt")
	_ = os.WriteFile(sub, []byte("s"), 0o644)
	rows := SubtitleRows([]SubFile{{Name: "S01E01.chs.srt", Lang: "zh", Label: "简体中文", Path: sub}})
	if len(rows) != 1 || rows[0].Format != "srt" || rows[0].Lang != "zh" || rows[0].Mtime == 0 {
		t.Fatalf("rows=%+v", rows)
	}
	old := map[string]int64{"a.mkv": 1, "b.mkv": 2, "c.mkv": 3}
	keep := map[string]bool{"b.mkv": true}
	stale := StaleFiles(old, keep)
	if len(stale) != 2 || stale[0].Rel != "a.mkv" || stale[0].ID != 1 || stale[1].Rel != "c.mkv" || stale[1].ID != 3 {
		t.Fatalf("stale=%+v", stale)
	}
}

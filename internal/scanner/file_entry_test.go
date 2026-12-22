package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMediaFileFor(t *testing.T) {
	dir := t.TempDir()
	w := func(n, body string) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("S01E02.mkv", "12345")
	w("S01E02.chs.srt", "s")
	w("S01E03.strm", "http://example/x.m3u8")
	fe := MediaFileFor(dir, "Show/Season 1", "S01E02.mkv", 0, true)
	if fe.Kind != "local" || fe.Container != "mkv" || fe.Size != 5 || fe.Mtime == 0 {
		t.Fatalf("fe=%+v", fe)
	}
	if fe.EpSeason != 1 || fe.EpNo != 2 || fe.IsPrimary != 1 || fe.HasSub != 1 || len(fe.Subs) != 1 {
		t.Fatalf("fe=%+v", fe)
	}
	// itemSeason overrides parsed season; non-primary flag.
	fe = MediaFileFor(dir, "Show/Season 1", "S01E03.strm", 5, false)
	if fe.Kind != "strm" || fe.StrmURL != "http://example/x.m3u8" || fe.EpSeason != 5 || fe.EpNo != 3 || fe.IsPrimary != 0 {
		t.Fatalf("strm fe=%+v", fe)
	}
	// Non-episode file keeps itemSeason with episode 0.
	fe = MediaFileFor(dir, "Movie", "Movie.2024.mp4", 0, true)
	if fe.EpSeason != 0 || fe.EpNo != 0 || fe.VersionLabel == "" || fe.RelKey != "Movie.2024.mp4" {
		t.Fatalf("movie fe=%+v", fe)
	}
}

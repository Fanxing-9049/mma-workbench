package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalEpisodeThumb(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "仙逆 - S01E01 - 离乡.strm")
	if err := os.WriteFile(video, []byte("http://x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := localEpisodeThumb(video); got != "" {
		t.Fatalf("no thumb yet: %q", got)
	}
	thumb := filepath.Join(dir, "仙逆 - S01E01 - 离乡-thumb.jpg")
	if err := os.WriteFile(thumb, []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := localEpisodeThumb(video); got != thumb {
		t.Fatalf("thumb = %q want %q", got, thumb)
	}
	// Case-insensitive fallback.
	video2 := filepath.Join(dir, "Show.S01E02.mkv")
	_ = os.WriteFile(video2, []byte("x"), 0o644)
	thumb2 := filepath.Join(dir, "show.s01e02-THUMB.jpg")
	_ = os.WriteFile(thumb2, []byte("jpg"), 0o644)
	if got := localEpisodeThumb(video2); got != thumb2 {
		t.Fatalf("case-insensitive thumb = %q want %q", got, thumb2)
	}
}

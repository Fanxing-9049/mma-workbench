package server

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindItemPosterPrefersPerItemFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"poster.jpg", "poster.png", "Movie-poster.jpg", "backdrop.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := filepath.Join(dir, "Movie-poster.jpg")
	if got := findItemPoster(dir); got != want {
		t.Fatalf("findItemPoster = %q, want %q", got, want)
	}
}

func TestFindItemPosterIgnoresGenericPosterOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "poster.jpg"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findItemPoster(dir); got != "" {
		t.Fatalf("findItemPoster = %q, want empty for generic poster", got)
	}
}

func TestNotifyPosterPathUsesPerItemScrapedPoster(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "artwork", "pub123-poster.jpg")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{DataDir: dir}}
	if got := s.notifyPosterPath("pub123"); got != p {
		t.Fatalf("notifyPosterPath = %q, want %q", got, p)
	}
}

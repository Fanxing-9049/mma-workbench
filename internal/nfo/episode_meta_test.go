package nfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEpisodeMeta(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "仙逆 - S01E01 - 离乡.strm")
	if err := os.WriteFile(video, []byte("http://x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if title, plot := EpisodeMeta(video); title != "" || plot != "" {
		t.Fatalf("no nfo should be empty: %q %q", title, plot)
	}
	nfoBody := `<?xml version="1.0" encoding="UTF-8"?>
<episodedetails><title>旧怨</title><plot>王林来到天道门，击杀了掌门。</plot></episodedetails>`
	if err := os.WriteFile(filepath.Join(dir, "仙逆 - S01E01 - 离乡.nfo"), []byte(nfoBody), 0o644); err != nil {
		t.Fatal(err)
	}
	title, plot := EpisodeMeta(video)
	if title != "旧怨" || plot != "王林来到天道门，击杀了掌门。" {
		t.Fatalf("title=%q plot=%q", title, plot)
	}
	// overview fallback
	nfo2 := filepath.Join(dir, "2.nfo")
	_ = os.WriteFile(nfo2, []byte(`<episodedetails><title>二</title><overview>第二集<b>简介</b></overview></episodedetails>`), 0o644)
	if _, plot := EpisodeMeta(filepath.Join(dir, "2.strm")); plot != "第二集" {
		t.Fatalf("overview fallback plot=%q", plot)
	}
	if _, plot := EpisodeMeta(""); plot != "" {
		t.Fatalf("empty path should return empty")
	}
}

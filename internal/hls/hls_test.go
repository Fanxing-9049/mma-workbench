package hls

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSegmentReady(t *testing.T) {
	dir := t.TempDir()
	if SegmentReady(dir, 0) {
		t.Fatal("empty dir must not be ready")
	}
	_ = os.WriteFile(filepath.Join(dir, "index.m3u8"), []byte("#EXTM3U\nseg_0.ts\n"), 0o644)
	if SegmentReady(dir, 0) {
		t.Fatal("missing segment file must not be ready")
	}
	_ = os.WriteFile(filepath.Join(dir, "seg_0.ts"), []byte("x"), 0o644)
	if !SegmentReady(dir, 0) {
		t.Fatal("segment 0 should be ready")
	}
	if SegmentReady(dir, 1) {
		t.Fatal("segment 1 must not be ready")
	}
}

func TestNewManagerStartsEmpty(t *testing.T) {
	m := New(Deps{})
	if m == nil || len(m.sessions) != 0 {
		t.Fatal("manager not initialized")
	}
}

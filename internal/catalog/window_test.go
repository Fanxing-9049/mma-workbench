package catalog

import "testing"

func TestPickFile(t *testing.T) {
	files := []map[string]any{
		{"rel_path": "a/S01E01.1080p.mkv", "host_path": "/m/a/S01E01.1080p.mkv"},
		{"rel_path": "a/S01E01.720p.mkv", "host_path": "/m/a/S01E01.720p.mkv"},
		{"rel_path": "b/S01E02.1080p.mkv", "host_path": "/m/b/S01E02.1080p.mkv"},
	}
	if PickFile(nil, "x") != nil {
		t.Fatal("nil files")
	}
	if got := PickFile(files, ""); got["rel_path"] != "a/S01E01.1080p.mkv" {
		t.Fatalf("empty ver -> %v", got)
	}
	if got := PickFile(files, "a/S01E01.720p.mkv"); got["rel_path"] != "a/S01E01.720p.mkv" {
		t.Fatalf("rel_path match -> %v", got)
	}
	if got := PickFile(files, "/m/a/S01E01.1080p.mkv"); got["rel_path"] != "a/S01E01.1080p.mkv" {
		t.Fatalf("host_path match -> %v", got)
	}
	if got := PickFile(files, "S01E02.1080p.mkv"); got["rel_path"] != "b/S01E02.1080p.mkv" {
		t.Fatalf("unique basename -> %v", got)
	}
	if got := PickFile(files, "S01E01.1080p.mkv"); got["rel_path"] != "a/S01E01.1080p.mkv" {
		t.Fatalf("ambiguous basename should fall back to first -> %v", got)
	}
}

func TestWindowStartAndIndex(t *testing.T) {
	// Centered window.
	if got := WindowStart(50, 100, 30, -1); got != 40 {
		t.Fatalf("centered start=%d", got)
	}
	if got := WindowStart(2, 100, 30, -1); got != 0 {
		t.Fatalf("centered clamp low start=%d", got)
	}
	if got := WindowStart(98, 100, 30, -1); got != 70 {
		t.Fatalf("centered clamp high start=%d", got)
	}
	// Explicit offset clamps to total.
	if got := WindowStart(50, 100, 30, 500); got != 100 {
		t.Fatalf("offset clamp start=%d", got)
	}
	if got := WindowStart(50, 100, 30, 20); got != 20 {
		t.Fatalf("offset start=%d", got)
	}
	rows := []map[string]any{{"id": "p1"}, {"id": "p2"}, {"id": "p3"}}
	if idx, ok := WindowIndex(rows, "p2", 11, 10, -1); !ok || idx != 1 {
		t.Fatalf("index=%d ok=%v", idx, ok)
	}
	// Arithmetic index wrong -> scans rows.
	if idx, ok := WindowIndex(rows, "p3", 10, 10, -1); !ok || idx != 2 {
		t.Fatalf("scan index=%d ok=%v", idx, ok)
	}
	// Absent item: centered window fails, explicit offset window returns idx=-1.
	if idx, ok := WindowIndex(rows, "px", 11, 10, -1); ok || idx != -1 {
		t.Fatalf("absent centered idx=%d ok=%v", idx, ok)
	}
	if idx, ok := WindowIndex(rows, "px", 11, 10, 10); !ok || idx != -1 {
		t.Fatalf("absent offset idx=%d ok=%v", idx, ok)
	}
}

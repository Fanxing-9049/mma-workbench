package server

import (
	"os"
	"path/filepath"
	"testing"
)

func gapItemIDs(out map[string]any) map[string]bool {
	ids := map[string]bool{}
	items, _ := out["items"].([]map[string]any)
	for _, it := range items {
		if id, _ := it["id"].(string); id != "" {
			ids[id] = true
		}
	}
	return ids
}

func TestRescanItemClearsGapItemsCache(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	var pub string
	if err := srv.cat.db.QueryRow("select public_id from item where rel_dir='测试剧集A' limit 1").Scan(&pub); err != nil {
		t.Fatal(err)
	}
	poster := filepath.Join(libRoot, "测试剧集A", "poster.jpg")

	// Prime the gap items cache with the poster present.
	out := srv.gapItems("", "poster", "", 1, 30)
	if gapItemIDs(out)[pub] {
		t.Fatalf("item should not be in poster-gap list before poster removed: %v", out)
	}
	if err := os.Remove(poster); err != nil {
		t.Fatal(err)
	}
	if !srv.cat.rescanItem(pub) {
		t.Fatal("rescanItem failed")
	}
	out = srv.gapItems("", "poster", "", 1, 30)
	if !gapItemIDs(out)[pub] {
		t.Fatalf("rescanItem did not clear gap items cache; item missing from poster gaps: %v", out)
	}

	// Restore the poster and confirm the cache refreshes in the other direction too.
	writeTestFile(t, poster, "fake-poster")
	if !srv.cat.rescanItem(pub) {
		t.Fatal("rescanItem failed")
	}
	out = srv.gapItems("", "poster", "", 1, 30)
	if gapItemIDs(out)[pub] {
		t.Fatalf("item still in poster-gap list after poster restored: %v", out)
	}
}

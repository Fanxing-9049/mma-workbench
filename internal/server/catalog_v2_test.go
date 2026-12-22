package server

import (
	nfopkg "mma/internal/nfo"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindPosterPrefersPosterOverFanart(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"x-fanart.jpg", "x-poster.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := filepath.Base(nfopkg.FindPoster(dir, []string{"x-fanart.jpg", "x-poster.jpg"}))
	if got != "x-poster.jpg" {
		t.Fatalf("nfopkg.FindPoster = %q, want x-poster.jpg", got)
	}
	if got := filepath.Base(preferPosterPath(filepath.Join(dir, "x-fanart.jpg"))); got != "x-poster.jpg" {
		t.Fatalf("preferPosterPath = %q", got)
	}
}

func TestCatalogSeriesKeyForSeasonFolder(t *testing.T) {
	if got := catalogSeriesTitle("第 1 季", "沧元图 (2023)/Season 1"); got != "沧元图 (2023)" {
		t.Fatalf("series title = %q", got)
	}
	if got := catalogSeriesKeyForItem("第 1 季", "沧元图 (2023)/Specials"); got != "沧元图 (2023)" {
		t.Fatalf("series key = %q", got)
	}
	if got := catalogSeriesKeyForItem("某剧 第二季", "某剧 第二季"); got != "某剧" {
		t.Fatalf("season suffix key = %q", got)
	}
}

func TestCatalogV2DerivedFieldsAndEmptyScanProtection(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	c := srv.cat
	if c == nil || c.db == nil {
		t.Fatal("catalog not ready")
	}

	// Derived series key + episode numbers from the initial scan/backfill.
	var seriesKey string
	var seasonNo int
	if err := c.db.QueryRow("select coalesce(series_key,''), coalesce(season_no,0) from item where title='测试剧集A' and deleted_at=0").Scan(&seriesKey, &seasonNo); err != nil {
		t.Fatalf("query item derived: %v", err)
	}
	if seriesKey != "测试剧集a" || seasonNo != 0 {
		t.Fatalf("item derived = series_key %q season %d", seriesKey, seasonNo)
	}
	for rel, want := range map[string]int{"S01E01.mp4": 1, "S01E02.mkv": 2} {
		var ep int
		if err := c.db.QueryRow("select coalesce(episode_no,0) from media_file where rel_path=?", rel).Scan(&ep); err != nil {
			t.Fatalf("query %s: %v", rel, err)
		}
		if ep != want {
			t.Fatalf("%s episode_no = %d, want %d", rel, ep, want)
		}
	}

	// Multi-season folders share one series_key and keep their own season_no.
	writeTestFile(t, filepath.Join(libRoot, "剧集B", "Season 1", "S01E01.mp4"), "b1")
	writeTestFile(t, filepath.Join(libRoot, "剧集B", "Season 2", "S02E01.mp4"), "b2")
	lib, ok := srv.catalogLibraryByName("测试库")
	if !ok {
		t.Fatal("library not found")
	}
	c.scanFolder(lib, libRoot, true)
	rows := c.queryMaps("select title, series_key, season_no, episode_no from item where title='剧集B' and deleted_at=0 order by season_no")
	if len(rows) != 2 {
		t.Fatalf("剧集B rows = %d: %#v", len(rows), rows)
	}
	if mapStr(rows[0], "series_key") != "剧集b" || mapStr(rows[1], "series_key") != "剧集b" {
		t.Fatalf("series keys = %q %q", mapStr(rows[0], "series_key"), mapStr(rows[1], "series_key"))
	}
	if mapInt64Must(rows[0], "season_no") != 1 || mapInt64Must(rows[1], "season_no") != 2 {
		t.Fatalf("season numbers = %v %v", rows[0]["season_no"], rows[1]["season_no"])
	}
	var bEp1, bEp2 int
	_ = c.db.QueryRow("select episode_no from media_file where rel_path='S01E01.mp4' and item_id=(select id from item where title='剧集B' and season_no=1)").Scan(&bEp1)
	_ = c.db.QueryRow("select episode_no from media_file where rel_path='S02E01.mp4' and item_id=(select id from item where title='剧集B' and season_no=2)").Scan(&bEp2)
	if bEp1 != 1 || bEp2 != 1 {
		t.Fatalf("multi-season episodes = %d %d", bEp1, bEp2)
	}

	// Probe cache: a fake video records an error row and is reused on the next call.
	var fid int64
	var host string
	if err := c.db.QueryRow("select id, host_path from media_file where rel_path='S01E01.mp4' limit 1").Scan(&fid, &host); err != nil {
		t.Fatal(err)
	}
	p1 := srv.mediaProbeCached(fid, host)
	if p1.Error == "" {
		t.Fatalf("expected ffprobe error for fake file, got %#v", p1)
	}
	_ = srv.mediaProbeCached(fid, host)
	var probeCount int
	if err := c.db.QueryRow("select count(*) from media_probe where media_file_id=?", fid).Scan(&probeCount); err != nil {
		t.Fatal(err)
	}
	if probeCount != 1 {
		t.Fatalf("media_probe rows = %d, want 1", probeCount)
	}

	// Empty scan protection: wipe files but keep the root directory.
	ents, err := os.ReadDir(libRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if err := os.RemoveAll(filepath.Join(libRoot, e.Name())); err != nil {
			t.Fatal(err)
		}
	}
	before := len(c.queryMaps("select id from item where library_id=(select id from library where name='测试库') and deleted_at=0"))
	c.scanLibrary(lib, true)
	after := len(c.queryMaps("select id from item where library_id=(select id from library where name='测试库') and deleted_at=0"))
	if after != before || after == 0 {
		t.Fatalf("empty scan changed items: before=%d after=%d", before, after)
	}
	c.statusMu.Lock()
	scanErr := c.lastScanErr
	c.statusMu.Unlock()
	if !strings.Contains(scanErr, "empty scan skipped") {
		t.Fatalf("lastScanErr = %q", scanErr)
	}
}

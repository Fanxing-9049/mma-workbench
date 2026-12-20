package catalog

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSeriesKeyStripsSeasonSuffix(t *testing.T) {
	if got := SeriesKey("某剧 第二季", ""); got != "某剧" {
		t.Fatalf("SeriesKey = %q", got)
	}
	if got := SeriesKey("Show S02", ""); got != "show" {
		t.Fatalf("SeriesKey S02 = %q", got)
	}
	if got := SeriesTitle("第 1 季", "某剧/Season 1"); got != "某剧" {
		t.Fatalf("SeriesTitle = %q", got)
	}
}

func TestEpisodeInfoVariants(t *testing.T) {
	cases := []struct {
		path string
		s, e int
		ok   bool
	}{
		{"/lib/Show/Season 2/S02E03.mkv", 2, 3, true},
		{"/lib/Show/第2集.mp4", 1, 2, true},
		{"/lib/Show/E05.mkv", 1, 5, true},
		{"/lib/Show/12.mp4", 1, 12, true},
	}
	for _, c := range cases {
		s, e, ok := EpisodeInfoLoose(c.path)
		if ok != c.ok || s != c.s || e != c.e {
			t.Fatalf("EpisodeInfoLoose(%q) = %d,%d,%v want %d,%d,%v", c.path, s, e, ok, c.s, c.e, c.ok)
		}
	}
	if n, ok := FolderSeason("/lib/Show/Season 3/x.mkv"); !ok || n != 3 {
		t.Fatalf("FolderSeason = %d,%v", n, ok)
	}
	if !IsSeasonFolderName("Season 1") || !IsSeasonFolderName("S02") || IsSeasonFolderName("Extras") {
		t.Fatal("IsSeasonFolderName mismatch")
	}
}

func TestEnsureV2SchemaBackfillsAndIsIdempotent(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/c.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table item(id integer primary key, title text, rel_dir text);
		create table media_file(id integer primary key, item_id integer, rel_path text);
		create table meta(k text primary key, v text);
		insert into item values(1,'某剧 第二季','某剧/Season 2');
		insert into media_file values(10,1,'某剧/Season 2/S02E03.mkv')`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := EnsureV2Schema(db); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	var series string
	var season, episode int
	if err := db.QueryRow(`select series_key, season_no, episode_no from item where id=1`).Scan(&series, &season, &episode); err != nil {
		t.Fatal(err)
	}
	if series != "某剧" || season != 2 {
		t.Fatalf("item backfill series=%q season=%d", series, season)
	}
	if err := db.QueryRow(`select season_no, episode_no from media_file where id=10`).Scan(&season, &episode); err != nil {
		t.Fatal(err)
	}
	if season != 2 || episode != 3 {
		t.Fatalf("file backfill season=%d episode=%d", season, episode)
	}
	var ver string
	_ = db.QueryRow(`select v from meta where k='catalog_derived_version'`).Scan(&ver)
	if ver != DerivedVersion {
		t.Fatalf("derived version = %q", ver)
	}
}

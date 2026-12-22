package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFolderMetaSeasonParentNfo(t *testing.T) {
	root := t.TempDir()
	show := filepath.Join(root, "剧名 (2024)")
	season := filepath.Join(show, "Season 1")
	if err := os.MkdirAll(season, 0o755); err != nil {
		t.Fatal(err)
	}
	writeF := func(p, body string) {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeF(filepath.Join(show, "tvshow.nfo"), `<?xml version="1.0"?><tvshow><title>剧名</title><year>2024</year><plot>简介</plot><premiered>2024-05-06</premiered><genre>剧情</genre><genre>悬疑</genre><tag>t1</tag><actor><name>演员甲</name></actor></tvshow>`)
	writeF(filepath.Join(show, "poster.jpg"), "p")
	writeF(filepath.Join(season, "S01E01.mkv"), "v")
	writeF(filepath.Join(season, "S01E02.mkv"), "v")
	writeF(filepath.Join(season, "S01E01.chs.srt"), "s")

	m, err := ReadFolderMeta(season, root, "剧名 (2024)/Season 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Videos) != 2 || m.Videos[0] != "S01E01.mkv" {
		t.Fatalf("videos=%v", m.Videos)
	}
	if m.Title != "剧名" || m.Year != 2024 || m.Premiere == 0 || m.Ov != "简介" {
		t.Fatalf("meta=%+v", m)
	}
	if m.HasPoster != 1 || m.PosterPath == "" || m.HasOv != 1 {
		t.Fatalf("art=%+v", m)
	}
	if m.Tags != `["t1"]` || m.Genres != `["剧情","悬疑"]` || m.Actors != `["演员甲"]` {
		t.Fatalf("tags=%s genres=%s actors=%s", m.Tags, m.Genres, m.Actors)
	}
	if m.ItemSeason != 1 || m.SeriesKey == "" || m.NfoMtime == 0 || m.DirMtime == 0 || m.Newest == 0 {
		t.Fatalf("derived=%+v", m)
	}
	// Folder without videos yields an empty Videos list.
	empty := filepath.Join(root, "empty")
	_ = os.MkdirAll(empty, 0o755)
	if em, err := ReadFolderMeta(empty, root, "empty"); err != nil || len(em.Videos) != 0 {
		t.Fatalf("empty meta=%+v err=%v", em, err)
	}
	if _, err := ReadFolderMeta(filepath.Join(root, "nope"), root, "nope"); err == nil {
		t.Fatal("missing folder should error")
	}
}

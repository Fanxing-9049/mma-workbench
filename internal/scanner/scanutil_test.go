package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSubHelpers(t *testing.T) {
	if !IsExtraDir("Trailers") || IsExtraDir("Season 1") {
		t.Fatal("IsExtraDir mismatch")
	}
	if !IsSubtitleFile("a.SRT") || IsSubtitleFile("a.mp4") {
		t.Fatal("IsSubtitleFile mismatch")
	}
	if SubLangOf("x.zh.srt") != "zh" || SubLangOf("x.eng.srt") != "en" || SubLangOf("x.jpn.srt") != "ja" || SubLangOf("x.unk.srt") != "zh" {
		t.Fatal("SubLangOf mismatch")
	}
	if SubLabelOf("S01E01", "S01E01.chs.srt") != "简体中文" || SubLabelOf("S01E01", "S01E01.eng.srt") != "English" {
		t.Fatal("SubLabelOf mismatch")
	}
	if SubLabelOf("S01E01", "S01E01.srt") != "外挂字幕" {
		t.Fatal("SubLabelOf plain mismatch")
	}
}

func TestListSubsAndDirHelpers(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("S01E01.mkv", "v")
	write("S01E01.chs.srt", "s")
	write("S01E02.srt", "s")
	write("empty.srt", "")
	write("S01E01.nfo", "<tvshow/>")
	if !DirHasVideo(dir) {
		t.Fatal("DirHasVideo false")
	}
	subs := ListSubs(filepath.Join(dir, "S01E01.mkv"))
	if len(subs) != 1 || subs[0].Name != "S01E01.chs.srt" || subs[0].Label != "简体中文" || subs[0].Path == "" {
		t.Fatalf("subs = %#v", subs)
	}
	if got := FindNfoFile(dir); filepath.Base(got) != "S01E01.nfo" {
		t.Fatalf("nfo = %q", got)
	}
	if ParsePremiereValue("0000-00-00") != 0 || ParsePremiereValue("2024-05-06") == 0 || ParsePremiereValue(int64(5)) != 5 {
		t.Fatal("ParsePremiereValue mismatch")
	}
}

func TestWalkVideoDirs(t *testing.T) {
	root := t.TempDir()
	mk := func(rel string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("Show A/S01E01.mkv")
	mk("Show A/Trailers/t.mp4")
	mk(".hidden/x.mkv")
	mk("Show B/S01E01.mkv")
	mk("Show C/Season 1/S01E01.mkv")
	got := map[string]bool{}
	seen, aborted := WalkVideoDirs(root, 4, nil, func(dirpath, rel string, _ int64) {
		got[rel] = true
	})
	if aborted || len(seen) != 3 || !got["Show A"] || !got["Show B"] || !got["Show C/Season 1"] {
		t.Fatalf("seen=%v aborted=%v", seen, aborted)
	}
	if seen["Show A/Trailers"] || seen[".hidden"] {
		t.Fatalf("extra/hidden dir reported: %v", seen)
	}
	// maxDepth 0 only reports a root that directly holds a video.
	if seen, _ := WalkVideoDirs(root, 0, nil, nil); len(seen) != 0 {
		t.Fatalf("depth 0 seen=%v", seen)
	}
	// stopped aborts the walk.
	if _, aborted := WalkVideoDirs(root, 4, func() bool { return true }, nil); !aborted {
		t.Fatal("stopped walk not aborted")
	}
}

func TestDirHasNfoPoster(t *testing.T) {
	dir := t.TempDir()
	if nfo, poster := DirHasNfoPoster(dir); nfo || poster {
		t.Fatalf("empty dir: %v %v", nfo, poster)
	}
	_ = os.WriteFile(filepath.Join(dir, "tvshow.NFO"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "Poster.jpg"), []byte("x"), 0o644)
	if nfo, poster := DirHasNfoPoster(dir); !nfo || !poster {
		t.Fatalf("filled dir: %v %v", nfo, poster)
	}
	if nfo, poster := DirHasNfoPoster(filepath.Join(dir, "missing")); nfo || poster {
		t.Fatal("missing dir should return false")
	}
}

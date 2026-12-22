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

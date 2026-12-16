package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSubtitleDetectionAndConvert(t *testing.T) {
	dir := t.TempDir()
	vid := filepath.Join(dir, "ABC-123.mp4")
	os.WriteFile(vid, []byte("x"), 0644)
	os.WriteFile(filepath.Join(dir, "ABC-123.chs.srt"), []byte("1\r\n00:00:01,000 --> 00:00:03,500\r\n你好\r\n\r\n2\r\n00:00:04,000 --> 00:00:06,000\r\n世界\r\n"), 0644)
	subs := listSubFiles(vid)
	if len(subs) != 1 || subs[0].Lang != "zh" {
		t.Fatalf("subs=%+v", subs)
	}
	if !hasExternalSub(vid) {
		t.Fatal("extZh should be true")
	}
	vtt, err := subtitleToVTT(subs[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(vtt)
	if !strings.HasPrefix(s, "WEBVTT") || !strings.Contains(s, "00:00:01.000 --> 00:00:03.500") {
		t.Fatalf("bad vtt: %q", s)
	}
}

func TestASSConvert(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.ass")
	os.WriteFile(p, []byte("[Script Info]\nTitle: x\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:01.20,0:00:03.50,Default,,0,0,0,,{\\an8}你好\\N世界\n"), 0644)
	vtt, err := subtitleToVTT(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(vtt)
	if !strings.Contains(s, "00:00:01.200 --> 00:00:03.500") || !strings.Contains(s, "你好\n世界") {
		t.Fatalf("bad ass vtt: %q", s)
	}
}

func TestSMBParse(t *testing.T) {
	cases := []string{
		`smb://user:secret@192.168.1.2/share/sub/dir`,
		`\\192.168.1.2\share\sub\dir`,
	}
	for i, c := range cases {
		s, ok := parseSMBPath(c)
		if !ok || s.host != "192.168.1.2" || s.share != "share" || s.rest != "sub/dir" {
			t.Fatalf("case %s -> %+v ok=%v", c, s, ok)
		}
		if i == 0 && (s.user != "user" || s.pass != "secret") {
			t.Fatalf("case %s user/pass -> %+v", c, s)
		}
	}
}

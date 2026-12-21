package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSubtitleToVTT(t *testing.T) {
	dir := t.TempDir()
	srt := filepath.Join(dir, "a.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:01,000 --> 00:00:02,500\n你好\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := SubtitleToVTT(srt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "00:00:01.000 --> 00:00:02.500") || !strings.Contains(string(out), "你好") {
		t.Fatalf("srt vtt = %q", out)
	}
	ass := filepath.Join(dir, "b.ass")
	if err := os.WriteFile(ass, []byte("[Events]\nDialogue: 0,0:00:03.50,0:00:05.00,Default,,0,0,0,,{\\i1}hello{\\i0}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = SubtitleToVTT(ass)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "00:00:03.500 --> 00:00:05.000") || !strings.Contains(string(out), "hello") || strings.Contains(string(out), "{\\i1}") {
		t.Fatalf("ass vtt = %q", out)
	}
}

func TestDecodeSubtitleTextGBK(t *testing.T) {
	gbk := []byte{0xC4, 0xE3, 0xBA, 0xC3} // 你好 in GB18030
	if got := DecodeSubtitleText(gbk); got != "你好" {
		t.Fatalf("decode = %q", got)
	}
}

func TestProbeInputMissingFile(t *testing.T) {
	info := ProbeInput(filepath.Join(t.TempDir(), "nope.mkv"), "", 2*time.Second)
	if info.Error == "" {
		t.Fatalf("expected error for missing file, got %#v", info)
	}
}

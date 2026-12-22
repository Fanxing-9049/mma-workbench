package emby

import "testing"

func TestSubtitleStreams(t *testing.T) {
	if got := SubtitleStreams(nil, 7, "mv_x", "tok"); got != nil {
		t.Fatalf("nil rows -> %v", got)
	}
	rows := []map[string]any{
		{"rel_path": "S01E01.chs.srt", "lang": "", "label": "", "format": ""},
		{"rel_path": "S01E01.eng.ass", "lang": "eng", "label": "English", "format": "ASS"},
		{"rel_path": "S01E01.jp.vtt", "lang": "jpn", "label": "日本語", "format": "vtt"},
	}
	out := SubtitleStreams(rows, 7, "mv_x", "tok")
	if len(out) != 3 {
		t.Fatalf("out=%+v", out)
	}
	if out[0]["Index"] != 2 || out[0]["Codec"] != "srt" || out[0]["Language"] != "chi" || out[0]["DisplayTitle"] != "S01E01.chs.srt" {
		t.Fatalf("row0=%+v", out[0])
	}
	if out[0]["IsDefault"] != true || out[1]["IsDefault"] != false || out[0]["IsExternal"] != true {
		t.Fatalf("flags=%+v %+v", out[0], out[1])
	}
	if out[0]["DeliveryUrl"] != "/emby/Videos/mv_x/7/Subtitles/0/Stream.vtt?api_key=tok" {
		t.Fatalf("url0=%v", out[0]["DeliveryUrl"])
	}
	if out[1]["Codec"] != "ass" || out[1]["Index"] != 3 || out[1]["DisplayTitle"] != "English" {
		t.Fatalf("row1=%+v", out[1])
	}
	if out[2]["Codec"] != "vtt" || out[2]["Index"] != 4 {
		t.Fatalf("row2=%+v", out[2])
	}
	// Unknown format falls back to srt; empty token omits api_key.
	out2 := SubtitleStreams([]map[string]any{{"rel_path": "a.sub", "format": "sub"}}, 9, "ep_1", "")
	if out2[0]["Codec"] != "srt" || out2[0]["DeliveryUrl"] != "/emby/Videos/ep_1/9/Subtitles/0/Stream.vtt" {
		t.Fatalf("out2=%+v", out2[0])
	}
}

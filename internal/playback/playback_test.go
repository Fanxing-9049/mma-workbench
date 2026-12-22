package playback

import (
	"strings"
	"testing"

	"mma/internal/emby"
	"mma/internal/media"
)

func TestSourcesDirectPlayAndTranscode(t *testing.T) {
	probe := media.ProbeInfo{Container: "mkv", VCodec: "hevc", ACodec: "aac", Width: 3840, Height: 2160, DurationMs: 60000, Bitrate: 8000}
	d := Deps{
		Probe:     func(int64, string) media.ProbeInfo { return probe },
		ProbeStrm: func(int64, string) media.ProbeInfo { return probe },
		SubtitleStreams: func(int64, string, string) []map[string]any {
			return []map[string]any{{"Type": "Subtitle", "Index": 2, "Codec": "srt"}}
		},
	}
	s := New(d)
	files := []File{{File: map[string]any{"id": int64(42), "host_path": "/lib/show/S01E01.mkv", "size": int64(1234)}}}
	// nil profile -> direct play allowed.
	out := s.SourcesForFilesProfile("ep_pub_42", files, nil, 0, "tok en")
	if len(out) != 1 {
		t.Fatalf("sources = %#v", out)
	}
	src := out[0]
	if src["SupportsDirectPlay"] != true || src["SupportsTranscoding"] != false {
		t.Fatalf("direct play src = %#v", src)
	}
	if src["Id"] != "42" || src["Container"] != "mkv" || src["RunTimeTicks"] != int64(600000000) {
		t.Fatalf("src fields = %#v", src)
	}
	if !strings.Contains(src["Path"].(string), "api_key=tok+en") {
		t.Fatalf("path token = %v", src["Path"])
	}
	if ms := src["MediaStreams"].([]map[string]any); len(ms) != 3 {
		t.Fatalf("streams = %#v", ms)
	}
	// Profile that only direct-plays h264/mp4 -> transcode to HLS.
	prof := &emby.DeviceProfile{}
	prof.DirectPlayProfiles = append(prof.DirectPlayProfiles, struct {
		Container  string `json:"Container"`
		Type       string `json:"Type"`
		VideoCodec string `json:"VideoCodec"`
		AudioCodec string `json:"AudioCodec"`
	}{Container: "mp4", Type: "Video", VideoCodec: "h264", AudioCodec: "aac"})
	out = s.SourcesForFilesProfile("ep_pub_42", files, prof, 50000000, "tok")
	src = out[0]
	if src["SupportsDirectPlay"] != false || src["SupportsTranscoding"] != true {
		t.Fatalf("transcode src = %#v", src)
	}
	tu := src["TranscodingUrl"].(string)
	if !strings.Contains(tu, "/Videos/ep_pub_42/master.m3u8?MediaSourceId=42&StartTimeTicks=50000000&api_key=tok") {
		t.Fatalf("transcoding url = %q", tu)
	}
	if src["TranscodingSubProtocol"] != "hls" || src["TranscodingContainer"] != "ts" {
		t.Fatalf("transcoding meta = %#v", src)
	}
}

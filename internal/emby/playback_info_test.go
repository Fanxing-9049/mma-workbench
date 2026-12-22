package emby

import "testing"

func TestParsePlaybackInfo(t *testing.T) {
	d := map[string]any{
		"PlaySessionId": "ps1",
		"MediaSources": []any{map[string]any{
			"Id": "ms1", "Container": "mkv", "RunTimeTicks": float64(9000000000),
			"MediaStreams": []any{
				map[string]any{"Type": "Audio", "Codec": "aac"},
				map[string]any{"Type": "Subtitle", "Codec": "subrip"},
				map[string]any{"Type": "Video", "Codec": "hevc", "Width": float64(3840), "Height": float64(2160)},
				map[string]any{"Type": "Video", "Codec": "h264", "Width": float64(1280), "Height": float64(720)},
				map[string]any{"Type": "Audio", "Codec": "flac"},
			},
		}},
	}
	info := ParsePlaybackInfo(d)
	if info.Codec != "hevc" || info.ACodec != "aac" || info.Container != "mkv" {
		t.Fatalf("info=%+v", info)
	}
	if info.Width != 3840 || info.Height != 2160 || info.DurationTicks != 9000000000 {
		t.Fatalf("info=%+v", info)
	}
	if info.MediaSourceID != "ms1" || info.PlaySessionID != "ps1" {
		t.Fatalf("ids=%+v", info)
	}
	// Empty / malformed responses yield a zero struct.
	if got := ParsePlaybackInfo(nil); got.Codec != "" || got.Width != 0 {
		t.Fatalf("nil info=%+v", got)
	}
	if got := ParsePlaybackInfo(map[string]any{"MediaSources": []any{"bad"}}); got.Container != "" {
		t.Fatalf("bad info=%+v", got)
	}
}

func TestPlaybackPosition(t *testing.T) {
	if got := PlaybackPosition(map[string]any{"UserData": map[string]any{"PlaybackPositionTicks": float64(123)}}); got != 123 {
		t.Fatalf("pos=%d", got)
	}
	if got := PlaybackPosition(map[string]any{"UserData": map[string]any{"PlaybackPositionTicks": int64(45)}}); got != 45 {
		t.Fatalf("pos=%d", got)
	}
	if got := PlaybackPosition(nil); got != 0 {
		t.Fatalf("nil pos=%d", got)
	}
	if got := PlaybackPosition(map[string]any{"UserData": "x"}); got != 0 {
		t.Fatalf("bad pos=%d", got)
	}
}

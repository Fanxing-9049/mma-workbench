package emby

import "testing"

func TestParseDeviceProfileAndDirectPlay(t *testing.T) {
	body := []byte(`{"DeviceProfile":{"DirectPlayProfiles":[{"Container":"mp4","Type":"Video","VideoCodec":"h264,hevc","AudioCodec":"aac"}]},"StartPositionTicks":12345,"IsPlayback":true}`)
	prof, start, intent := ParseDeviceProfile(body)
	if prof == nil || start != 12345 || !intent {
		t.Fatalf("prof=%v start=%d intent=%v", prof, start, intent)
	}
	if !ProfileDirectPlay(prof, "mp4", "h265", "aac") {
		t.Fatal("hevc should direct play as h265 alias")
	}
	if ProfileDirectPlay(prof, "mkv", "hevc", "aac") {
		t.Fatal("mkv should not direct play")
	}
	if !ProfileDirectPlay(nil, "mkv", "hevc", "aac") {
		t.Fatal("nil profile should allow direct play")
	}
	if p, s, i := ParseDeviceProfile(nil); p != nil || s != 0 || i {
		t.Fatal("empty body should be ignored")
	}
}

func TestHLSSegmentMath(t *testing.T) {
	if HLSSegStart(0) != 0 || HLSSegStart(1) != 1 || HLSSegStart(2) != 3 {
		t.Fatalf("starts: %v %v %v", HLSSegStart(0), HLSSegStart(1), HLSSegStart(2))
	}
	if HLSSegIndex(0.5) != 0 || HLSSegIndex(1.5) != 1 || HLSSegIndex(3.0) != 2 {
		t.Fatalf("indexes: %d %d %d", HLSSegIndex(0.5), HLSSegIndex(1.5), HLSSegIndex(3.0))
	}
	if HLSSegCount(0) != 1 || HLSSegCount(1) != 1 || HLSSegCount(2) != 2 || HLSSegCount(3) != 2 || HLSSegCount(3.1) != 3 {
		t.Fatalf("counts: %d %d %d %d %d", HLSSegCount(0), HLSSegCount(1), HLSSegCount(2), HLSSegCount(3), HLSSegCount(3.1))
	}
	if d := HLSSegDuration(0, 10); d != 1 {
		t.Fatalf("first dur=%v", d)
	}
	if d := HLSSegDuration(1, 2.5); d != 1.5 {
		t.Fatalf("clamped dur=%v", d)
	}
	if d := HLSSegDuration(5, 2); d != 0 {
		t.Fatalf("past-end dur=%v", d)
	}
}

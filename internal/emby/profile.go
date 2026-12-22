package emby

import (
	"encoding/json"
	"strings"
)

// DeviceProfile is the subset of Emby client capabilities MMA inspects.
type DeviceProfile struct {
	DirectPlayProfiles []struct {
		Container  string `json:"Container"`
		Type       string `json:"Type"`
		VideoCodec string `json:"VideoCodec"`
		AudioCodec string `json:"AudioCodec"`
	} `json:"DirectPlayProfiles"`
}

// ParseDeviceProfile decodes a PlaybackInfo request body. It returns the
// profile (nil when empty), the start position ticks, and the playback intent.
func ParseDeviceProfile(body []byte) (*DeviceProfile, int64, bool) {
	if len(body) == 0 {
		return nil, 0, false
	}
	var wrapper struct {
		DeviceProfile      DeviceProfile `json:"DeviceProfile"`
		StartTimeTicks     int64         `json:"StartTimeTicks"`
		StartPositionTicks int64         `json:"StartPositionTicks"`
		IsPlayback         bool          `json:"IsPlayback"`
		AutoOpenLiveStream bool          `json:"AutoOpenLiveStream"`
	}
	if json.Unmarshal(body, &wrapper) != nil {
		return nil, 0, false
	}
	start := wrapper.StartTimeTicks
	if start <= 0 {
		start = wrapper.StartPositionTicks
	}
	playbackIntent := wrapper.IsPlayback || wrapper.AutoOpenLiveStream
	if len(wrapper.DeviceProfile.DirectPlayProfiles) == 0 {
		return nil, start, playbackIntent
	}
	return &wrapper.DeviceProfile, start, playbackIntent
}

// ProfileListHas reports whether a comma-separated capability list contains val.
func ProfileListHas(list, val string) bool {
	val = strings.ToLower(strings.TrimSpace(val))
	if list == "" {
		return true
	}
	for _, item := range strings.Split(list, ",") {
		if strings.ToLower(strings.TrimSpace(item)) == val {
			return true
		}
	}
	return false
}

// ProfileDirectPlay reports whether the client can direct-play the given codecs.
func ProfileDirectPlay(prof *DeviceProfile, container, vcodec, acodec string) bool {
	if prof == nil {
		return true
	}
	vc := strings.ToLower(strings.TrimSpace(vcodec))
	if vc == "" {
		return true
	}
	if vc == "h265" {
		vc = "hevc"
	}
	ct := strings.ToLower(strings.TrimSpace(container))
	if ct == "strm" || ct == "" {
		ct = "mp4"
	}
	ac := strings.ToLower(strings.TrimSpace(acodec))
	for _, p := range prof.DirectPlayProfiles {
		if !strings.EqualFold(p.Type, "Video") {
			continue
		}
		if !ProfileListHas(p.Container, ct) {
			continue
		}
		if !ProfileListHas(p.VideoCodec, vc) {
			continue
		}
		if ac != "" && p.AudioCodec != "" && !ProfileListHas(p.AudioCodec, ac) {
			continue
		}
		return true
	}
	return false
}

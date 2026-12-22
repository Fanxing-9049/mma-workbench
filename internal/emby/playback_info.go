package emby

// PlaybackInfo is the subset of a PlaybackInfo response MMA uses.
type PlaybackInfo struct {
	Codec, ACodec, Container     string
	MediaSourceID, PlaySessionID string
	Width, Height                int
	DurationTicks                int64
}

func numIntOf(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	}
	return 0
}

func numInt64Of(v any) int64 {
	switch t := v.(type) {
	case int:
		return int64(t)
	case int64:
		return t
	case float64:
		return int64(t)
	}
	return 0
}

// ParsePlaybackInfo extracts the first media source and its first video/audio
// streams from a PlaybackInfo JSON response.
func ParsePlaybackInfo(d any) PlaybackInfo {
	dm, _ := d.(map[string]any)
	ms := map[string]any{}
	if arr, ok := dm["MediaSources"].([]any); ok && len(arr) > 0 {
		ms, _ = arr[0].(map[string]any)
	}
	if ms == nil {
		ms = map[string]any{}
	}
	streams, _ := ms["MediaStreams"].([]any)
	v, a := map[string]any{}, map[string]any{}
	for _, st := range streams {
		sm, _ := st.(map[string]any)
		if sm == nil {
			continue
		}
		if sm["Type"] == "Video" && len(v) == 0 {
			v = sm
		}
		if sm["Type"] == "Audio" && len(a) == 0 {
			a = sm
		}
	}
	return PlaybackInfo{
		Codec:         orEmpty(v["Codec"]),
		ACodec:        orEmpty(a["Codec"]),
		Container:     orEmpty(ms["Container"]),
		MediaSourceID: orEmpty(ms["Id"]),
		PlaySessionID: orEmpty(dm["PlaySessionId"]),
		Width:         numIntOf(v["Width"]),
		Height:        numIntOf(v["Height"]),
		DurationTicks: numInt64Of(ms["RunTimeTicks"]),
	}
}

// PlaybackPosition returns UserData.PlaybackPositionTicks from an Item response.
func PlaybackPosition(item any) int64 {
	im, ok := item.(map[string]any)
	if !ok {
		return 0
	}
	if ud, ok := im["UserData"].(map[string]any); ok {
		return numInt64Of(ud["PlaybackPositionTicks"])
	}
	return 0
}

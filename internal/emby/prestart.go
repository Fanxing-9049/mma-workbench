package emby

// PrestartSegment picks the HLS segment index to prestart for a playback
// request starting at startTicks (100ns ticks). Negative positions clamp to 0;
// a position at or past the end (runtimeTicks > 0) clamps to total-0.05s so
// ffmpeg still produces a segment. RuntimeTicks may be int64 or float64.
func PrestartSegment(startTicks int64, runtimeTicks any) int {
	startSec := float64(startTicks) / 1e7
	if startSec < 0 {
		startSec = 0
	}
	switch rt := runtimeTicks.(type) {
	case int64:
		if total := float64(rt) / 1e7; total > 0 && startSec >= total {
			startSec = total - 0.05
		}
	case float64:
		if total := rt / 1e7; total > 0 && startSec >= total {
			startSec = total - 0.05
		}
	}
	idx := HLSSegIndex(startSec)
	if idx < 0 {
		idx = 0
	}
	return idx
}

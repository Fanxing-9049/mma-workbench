package emby

import "math"

// HLS segment timing: the first segment is 1s (faster startup), the rest 2s.
const (
	HLSSegmentSeconds      = 2.0
	HLSFirstSegmentSeconds = 1.0
)

// HLSSegStart returns the start time of segment idx.
func HLSSegStart(idx int) float64 {
	if idx <= 0 {
		return 0
	}
	return HLSFirstSegmentSeconds + float64(idx-1)*HLSSegmentSeconds
}

// HLSSegIndex returns the segment index containing sec.
func HLSSegIndex(sec float64) int {
	if sec <= HLSFirstSegmentSeconds {
		return 0
	}
	return 1 + int((sec-HLSFirstSegmentSeconds)/HLSSegmentSeconds)
}

// HLSSegCount returns the number of segments needed for totalSec.
func HLSSegCount(totalSec float64) int {
	if totalSec <= 0 || totalSec <= HLSFirstSegmentSeconds {
		return 1
	}
	return 1 + int(math.Ceil((totalSec-HLSFirstSegmentSeconds)/HLSSegmentSeconds))
}

// HLSSegDuration returns the duration of segment idx, clamped to totalSec.
func HLSSegDuration(idx int, totalSec float64) float64 {
	start := HLSSegStart(idx)
	dur := HLSSegmentSeconds
	if idx == 0 {
		dur = HLSFirstSegmentSeconds
	}
	if rem := totalSec - start; rem < dur {
		dur = rem
	}
	if dur < 0 {
		dur = 0
	}
	return dur
}

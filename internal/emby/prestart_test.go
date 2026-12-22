package emby

import "testing"

func TestPrestartSegment(t *testing.T) {
	if got := PrestartSegment(0, int64(0)); got != 0 {
		t.Fatalf("zero=%d", got)
	}
	if got := PrestartSegment(-50000000, int64(0)); got != 0 {
		t.Fatalf("negative=%d", got)
	}
	// 30s into a 120s file (ticks: seconds * 1e7).
	sec := int64(10 * 1e7)
	if got, want := PrestartSegment(sec*3, int64(120*1e7)), HLSSegIndex(30); got != want {
		t.Fatalf("mid got=%d want=%d", got, want)
	}
	// At/after the end clamps to total-0.05s (both int64 and float64 runtimes).
	wantEnd := HLSSegIndex(120 - 0.05)
	if got := PrestartSegment(int64(130*1e7), int64(120*1e7)); got != wantEnd {
		t.Fatalf("past end int64 got=%d want=%d", got, wantEnd)
	}
	if got := PrestartSegment(int64(120*1e7), float64(120*1e7)); got != wantEnd {
		t.Fatalf("past end float64 got=%d want=%d", got, wantEnd)
	}
	// Unknown runtime type: plain segment index of the position.
	if got, want := PrestartSegment(sec*2, nil), HLSSegIndex(20); got != want {
		t.Fatalf("nil runtime got=%d want=%d", got, want)
	}
}

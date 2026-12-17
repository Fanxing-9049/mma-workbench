package main

import "testing"

func TestIntvalInt(t *testing.T) {
	if got := intval(-1); got != -1 {
		t.Fatalf("intval(int(-1)) = %d, want -1", got)
	}
	if got := intval(int32(5)); got != 5 {
		t.Fatalf("intval(int32(5)) = %d, want 5", got)
	}
}

func TestGapBatchStatusOfInt(t *testing.T) {
	it := map[string]any{"mdc_status": -1}
	st, ok := gapBatchStatusOf(it)
	if !ok || st != -1 {
		t.Fatalf("gapBatchStatusOf = (%d,%v), want (-1,true)", st, ok)
	}
	it2 := map[string]any{"mdc_status": 2}
	st2, ok2 := gapBatchStatusOf(it2)
	if !ok2 || st2 != 2 {
		t.Fatalf("gapBatchStatusOf = (%d,%v), want (2,true)", st2, ok2)
	}
}

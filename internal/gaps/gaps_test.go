package gaps

import "testing"

func TestBatchStateIsPerService(t *testing.T) {
	a, b := NewService(Deps{}), NewService(Deps{})
	a.SeedBatchJob("x")
	if a.BatchJobCount() != 1 {
		t.Fatalf("a count = %d", a.BatchJobCount())
	}
	if b.BatchJobCount() != 0 {
		t.Fatalf("b count = %d, want 0", b.BatchJobCount())
	}
	j, ok := a.BatchSnapshot("x")
	if !ok || j.ID != "x" || j.Status != "done" {
		t.Fatalf("snapshot = %+v ok=%v", j, ok)
	}
	if _, ok := b.BatchSnapshot("x"); ok {
		t.Fatal("b unexpectedly has job x")
	}
}

func TestStatInt(t *testing.T) {
	m := map[string]any{"a": int64(3), "b": 4, "c": float64(5), "d": "x"}
	if StatInt(m, "a") != 3 || StatInt(m, "b") != 4 || StatInt(m, "c") != 5 || StatInt(m, "d") != 0 {
		t.Fatalf("StatInt mismatch: %v", m)
	}
}

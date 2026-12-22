package nfo

import "testing"

func TestStringsAndJSONArray(t *testing.T) {
	m := map[string]any{"a": []string{"x", "y"}, "b": []any{" p ", 3, ""}, "c": "solo", "d": "  ", "e": 7}
	if got := Strings(m, "a"); len(got) != 2 || got[1] != "y" {
		t.Fatalf("a=%v", got)
	}
	if got := Strings(m, "b"); len(got) != 2 || got[0] != "p" || got[1] != "3" {
		t.Fatalf("b=%v", got)
	}
	if got := Strings(m, "c"); len(got) != 1 || got[0] != "solo" {
		t.Fatalf("c=%v", got)
	}
	if got := Strings(m, "d"); len(got) != 0 {
		t.Fatalf("d=%v", got)
	}
	if got := Strings(m, "e"); len(got) != 0 {
		t.Fatalf("e=%v", got)
	}
	if got := Strings(m, "missing"); len(got) != 0 {
		t.Fatalf("missing=%v", got)
	}
	if JSONStringArray(nil) != "[]" || JSONStringArray([]string{"a"}) != `["a"]` {
		t.Fatalf("json=%q %q", JSONStringArray(nil), JSONStringArray([]string{"a"}))
	}
}

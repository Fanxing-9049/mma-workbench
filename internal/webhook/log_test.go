package webhook

import (
	"strings"
	"testing"
)

func TestLogFilterWhere(t *testing.T) {
	f := LogFilter{Level: "Error", Category: "emby", Ok: "false", Q: "50%_off", Since: 10, Until: 20}
	cond, args := f.Where()
	for _, want := range []string{"lower(level) = ?", "lower(category) like ? escape", "ok = 0", "ts >= ?", "ts <= ?"} {
		if !strings.Contains(cond, want) {
			t.Fatalf("cond missing %q: %s", want, cond)
		}
	}
	if len(args) != 9 {
		t.Fatalf("args=%d: %v", len(args), args)
	}
	if args[0] != "error" || args[1] != "emby%" {
		t.Fatalf("args prefix = %v", args[:2])
	}
	if args[2] != `%50\%\_off%` || args[6] != `%50\%\_off%` {
		t.Fatalf("like escape = %q", args[2])
	}
}

func TestMergeSecrets(t *testing.T) {
	old := []Endpoint{{URL: "http://a", Secret: "s1"}, {URL: "http://b", Secret: "s2"}}
	in := []Endpoint{{URL: "http://a"}, {URL: "http://b", Secret: "new"}, {URL: "http://c"}}
	out := MergeSecrets(in, old)
	if out[0].Secret != "s1" || out[1].Secret != "new" || out[2].Secret != "" {
		t.Fatalf("merged = %+v", out)
	}
}

package access

import "testing"

func TestLibraryFromRows(t *testing.T) {
	if got := LibraryFromRows(nil); got != "" {
		t.Fatalf("nil rows = %q", got)
	}
	if got := LibraryFromRows([]map[string]any{{"lib": "电影"}, {"lib": "剧集"}}); got != "电影" {
		t.Fatalf("got %q", got)
	}
}

func TestStrmURLIndex(t *testing.T) {
	rows := []map[string]any{
		{"u": "http://a", "lib": "L1"},
		{"u": "http://a", "lib": "L2"},
		{"u": "", "lib": "L3"},
		{"u": "http://b", "lib": "L2"},
	}
	m := StrmURLIndex(rows)
	if len(m) != 2 || m["http://a"] != "L1" || m["http://b"] != "L2" {
		t.Fatalf("index = %#v", m)
	}
}

func TestStrmURLIndexLegacy(t *testing.T) {
	rows := []map[string]any{
		{"host_path": "/a/1.strm", "lib": "L1"},
		{"host_path": "/a/2.strm", "lib": "L2"},
		{"host_path": "/a/3.strm", "lib": "L2"},
	}
	files := map[string]string{"/a/1.strm": "http://x", "/a/2.strm": "http://x", "/a/3.strm": ""}
	m := StrmURLIndexLegacy(rows, func(p string) string { return files[p] })
	if len(m) != 1 || m["http://x"] != "L1" {
		t.Fatalf("legacy index = %#v", m)
	}
}

func TestStrmURLSet(t *testing.T) {
	set := StrmURLSet([]string{"/1", "/2", "/3"}, func(p string) string {
		if p == "/3" {
			return ""
		}
		return "http://" + p
	})
	if len(set) != 2 || !set["http:///1"] || !set["http:///2"] || set[""] {
		t.Fatalf("set = %#v", set)
	}
}

func TestStrmBackfillPlan(t *testing.T) {
	rows := []map[string]any{
		{"id": int64(1), "host_path": "/a"},
		{"id": int64(2), "host_path": "/b"},
		{"id": int64(3), "host_path": "/c"},
	}
	ups, skipped := StrmBackfillPlan(rows, func(p string) string {
		if p == "/b" {
			return ""
		}
		return "u" + p
	})
	if len(ups) != 2 || ups[0].ID != 1 || ups[0].URL != "u/a" || ups[1].ID != 3 || skipped != 1 {
		t.Fatalf("ups=%#v skipped=%d", ups, skipped)
	}
}

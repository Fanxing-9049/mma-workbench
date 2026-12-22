package home

import "testing"

func TestLibLatestRespectsAllowedAndDedupes(t *testing.T) {
	rows := []map[string]any{
		{"public_id": "p1", "title": "剧A", "num": "S01E02", "date_created": int64(100), "has_poster": int64(1), "has_backdrop": int64(0)},
		{"public_id": "p2", "title": "剧A", "num": "S01E01", "date_created": int64(90), "has_poster": int64(1), "has_backdrop": int64(0)},
		{"public_id": "p3", "title": "剧B", "num": "", "date_created": int64(80), "has_poster": int64(0), "has_backdrop": int64(1)},
	}
	var queries int
	s := New(Deps{
		CatQueryMaps: func(q string, args ...any) []map[string]any {
			queries++
			return rows
		},
	})
	out := s.LibLatest("lib1", 10, nil)
	items, _ := out["items"].([]map[string]any)
	if len(items) != 2 {
		t.Fatalf("items = %#v", out["items"])
	}
	if items[0]["id"] != "p1" || items[1]["id"] != "p3" {
		t.Fatalf("dedupe/order wrong: %#v", items)
	}
	if out := s.LibLatest("lib1", 10, map[string]bool{}); len(out["items"].([]any)) != 0 {
		t.Fatalf("blocked lib returned items: %#v", out)
	}
}

func TestLatestFallsBackToWeekAndScopes(t *testing.T) {
	counts := []int64{0, 2}
	ci := 0
	s := New(Deps{
		CatalogUsable: func() bool { return true },
		CatCount: func(q string, args ...any) int64 {
			n := counts[ci]
			if ci < len(counts)-1 {
				ci++
			}
			return n
		},
		CatQueryMaps: func(q string, args ...any) []map[string]any {
			return []map[string]any{{"public_id": "p9", "title": "新剧", "num": "", "date_created": int64(1700000000), "lib": "A"}}
		},
	})
	out := s.Latest(5, nil)
	if out["scope"] != "week" || out["total"].(int64) != 2 {
		t.Fatalf("latest = %#v", out)
	}
	items := out["items"].([]map[string]any)
	if len(items) != 1 || items[0]["poster"] != "/api/emby/poster?id=p9&v=2" {
		t.Fatalf("items = %#v", items)
	}
	empty := New(Deps{CatalogUsable: func() bool { return false }}).Latest(5, nil)
	if empty["total"].(int) != 0 || len(empty["items"].([]any)) != 0 {
		t.Fatalf("unusable latest = %#v", empty)
	}
}

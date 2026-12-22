package emby

import (
	"testing"
	"time"
)

func TestDateAndPage(t *testing.T) {
	if Date(0) != "" {
		t.Fatal("zero date should be empty")
	}
	if got, want := Date(1700000000), time.Unix(1700000000, 0).Format("2006-01-02T15:04:05.0000000Z"); got != want {
		t.Fatalf("Date = %q want %q", got, want)
	}
	if got := DateCreated(map[string]any{"date_created": int64(0), "premiere_date": int64(0)}); got != "1970-01-01T00:00:00.0000000Z" {
		t.Fatalf("DateCreated fallback = %q", got)
	}
	items := []map[string]any{{"a": 1}, {"a": 2}, {"a": 3}}
	out := Page(items, 1, 1)
	if out["TotalRecordCount"] != 3 || out["StartIndex"] != 1 || out["HasMore"] != true {
		t.Fatalf("Page = %#v", out)
	}
	if p := out["Items"].([]map[string]any); len(p) != 1 || p[0]["a"] != 2 {
		t.Fatalf("Page items = %#v", p)
	}
	if got := Page(nil, 0, 10); len(got["Items"].([]map[string]any)) != 0 || got["HasMore"] != false {
		t.Fatalf("Page nil = %#v", got)
	}
}

func TestTypesUnsupportedAndSort(t *testing.T) {
	if !TypesUnsupported("boxset, playlist") || TypesUnsupported("movie,boxset") || TypesUnsupported("") {
		t.Fatal("TypesUnsupported mismatch")
	}
	eps := []map[string]any{
		{"ParentIndexNumber": 2, "IndexNumber": 1},
		{"ParentIndexNumber": 1, "IndexNumber": 3},
		{"ParentIndexNumber": 1, "IndexNumber": 1},
	}
	SortEpisodes(eps)
	if eps[0]["IndexNumber"] != 1 || eps[1]["IndexNumber"] != 3 || eps[2]["ParentIndexNumber"] != 2 {
		t.Fatalf("sorted = %#v", eps)
	}
}

func TestGroupSeries(t *testing.T) {
	rows := []map[string]any{
		{"lib": "A", "title": "剧1", "series_key": "k1", "ec": int64(2), "id": int64(1)},
		{"lib": "A", "title": "剧1", "series_key": "k1", "ec": int64(2), "id": int64(2)},
		{"lib": "A", "title": "无集", "series_key": "k2", "ec": int64(0)},
		{"lib": "B", "title": "剧1", "series_key": "k1", "ec": int64(1), "id": int64(3)},
	}
	groups := GroupSeries(rows)
	if len(groups) != 2 {
		t.Fatalf("groups = %#v", groups)
	}
	if len(groups[0].Rows) != 2 || groups[0].Key != "A\x00k1" || groups[1].Key != "B\x00k1" {
		t.Fatalf("groups = %#v", groups)
	}
	if SeasonName(0) != "Specials" || SeasonName(2) != "Season 2" || SeasonNo(map[string]any{"season_no": int64(3)}) != 3 {
		t.Fatal("season helpers mismatch")
	}
}

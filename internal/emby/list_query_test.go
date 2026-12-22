package emby

import (
	"net/url"
	"testing"
)

func TestParseListQuery(t *testing.T) {
	lq := ParseListQuery(url.Values{})
	if lq.Lib != "" || lq.Filter != "any" || lq.Term != "" || lq.Page != 1 || lq.Size != 24 {
		t.Fatalf("defaults=%+v", lq)
	}
	lq = ParseListQuery(url.Values{"lib": {" 库A "}, "filter": {"poster"}, "q": {" 剧 "}, "page": {"3"}, "size": {"999"}})
	if lq.Lib != "库A" || lq.Filter != "poster" || lq.Term != "剧" || lq.Page != 3 || lq.Size != 60 {
		t.Fatalf("parsed=%+v", lq)
	}
	if got := ParseListQuery(url.Values{"filter": {"bogus"}}).Filter; got != "any" {
		t.Fatalf("bogus filter=%q", got)
	}
	if got := ParseListQuery(url.Values{"page": {"0"}, "size": {"0"}}); got.Page != 1 || got.Size != 1 {
		t.Fatalf("zero clamp=%+v", got)
	}
}

func TestListItem(t *testing.T) {
	row := map[string]any{"Id": "abc", "Name": "剧名", "Path": "/Media/115/x", "Images": `{"Primary":"x"}`, "Overview": " 简介 "}
	it := ListItem(row, "库A", "/Media/115/x", "mdc-1", "ABC-01", true, true)
	if it["id"] != "abc" || it["name"] != "剧名" || it["lib"] != "库A" || it["folder"] != "/Media/115/x" {
		t.Fatalf("it=%+v", it)
	}
	if it["has_poster"] != true || it["has_overview"] != true || it["has_nfo"] != true || it["has_poster_file"] != true {
		t.Fatalf("flags=%+v", it)
	}
	if it["poster"] != "/api/emby/poster?id=abc" || it["mdc_id"] != "mdc-1" || it["mdc_number"] != "ABC-01" {
		t.Fatalf("it=%+v", it)
	}
	it2 := ListItem(map[string]any{"Id": "z", "Images": "{}", "Overview": " "}, "库B", "/f", nil, "", false, false)
	if it2["has_poster"] != false || it2["has_overview"] != false || it2["has_nfo"] != false {
		t.Fatalf("it2=%+v", it2)
	}
}

package emby

import "testing"

func TestLibViews(t *testing.T) {
	out := LibViews([]LibView{{Name: "电影", PublicID: "p1", CollectionType: "movies"}}, "srv")
	if out["TotalRecordCount"] != 1 || out["HasMore"] != false {
		t.Fatalf("payload = %#v", out)
	}
	items := out["Items"].([]map[string]any)
	v := items[0]
	if v["Id"] != "lib_p1" || v["Type"] != "CollectionFolder" || v["CollectionType"] != "movies" || v["ServerId"] != "srv" {
		t.Fatalf("item = %#v", v)
	}
	if empty := LibViews(nil, "srv"); len(empty["Items"].([]map[string]any)) != 0 {
		t.Fatalf("empty items")
	}
}

func TestLibCollectionTypes(t *testing.T) {
	m := LibCollectionTypes([]map[string]any{
		{"name": "剧集", "sc": int64(3), "mc": int64(0)},
		{"name": "电影", "sc": int64(0), "mc": int64(5)},
		{"name": "混合", "sc": int64(2), "mc": int64(1)},
		{"name": "空", "sc": int64(0), "mc": int64(0)},
	})
	if m["剧集"] != "tvshows" || m["电影"] != "movies" || m["混合"] != "" || m["空"] != "movies" {
		t.Fatalf("types = %#v", m)
	}
}

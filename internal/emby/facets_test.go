package emby

import (
	"reflect"
	"testing"
)

func TestGenreNamesAndItems(t *testing.T) {
	rows := []map[string]any{
		{"genres": `["Drama"," Action ",""]`, "year": int64(2024)},
		{"genres": `["drama","Action"]`, "year": float64(2020)},
		{"genres": `not-json`, "year": int64(0)},
		{"genres": ``, "year": int64(1999)},
	}
	got := GenreNames(rows)
	want := []string{"Action", "Drama", "drama"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("genres=%v want %v", got, want)
	}
	items := GenreItems(got, "srv1")
	if len(items) != 3 || items[0]["Name"] != "Action" || items[0]["Id"] != "Action" || items[0]["Type"] != "Genre" || items[0]["IsFolder"] != true || items[0]["ServerId"] != "srv1" {
		t.Fatalf("items=%+v", items)
	}
	if g, y := FilterFacets(rows); !reflect.DeepEqual(g, want) || !reflect.DeepEqual(y, []string{"2024", "2020", "1999"}) {
		t.Fatalf("facets g=%v y=%v", g, y)
	}
	if g, y := FilterFacets(nil); len(g) != 0 || len(y) != 0 {
		t.Fatalf("empty facets g=%v y=%v", g, y)
	}
}

func TestCountsPayload(t *testing.T) {
	p := CountsPayload(3, 2, 10)
	if p["MovieCount"] != 3 || p["SeriesCount"] != 2 || p["EpisodeCount"] != 10 || p["ItemCount"] != 15 || p["ArtistCount"] != 0 {
		t.Fatalf("payload=%+v", p)
	}
}

package emby

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIDRoundTrips(t *testing.T) {
	lib, key := "电影", "某片"
	lib2, key2, ok := ParseSeriesID(SeriesID(lib, key))
	if !ok || lib2 != lib || key2 != key {
		t.Fatalf("series roundtrip: %q %q %v", lib2, key2, ok)
	}
	lib3, key3, season, ok := ParseSeasonID(SeasonID(lib, key, 2))
	if !ok || lib3 != lib || key3 != key || season != 2 {
		t.Fatalf("season roundtrip: %q %q %d %v", lib3, key3, season, ok)
	}
	pub, fid, ok := ParseEpisodeID("ep_pub123_456")
	if !ok || pub != "pub123" || fid != 456 {
		t.Fatalf("episode parse: %q %d %v", pub, fid, ok)
	}
	if _, _, ok := ParseEpisodeID("ep_bad"); ok {
		t.Fatal("bad episode id accepted")
	}
	if PersonName(PersonID("张三")) != "张三" || PersonName("x") != "" {
		t.Fatal("person roundtrip failed")
	}
	if !PersonJunk("未知演员") || PersonJunk("张三") {
		t.Fatal("PersonJunk mismatch")
	}
	if LibID("电影") != LibID("电影") || LibID("电影") == LibID("电视剧") {
		t.Fatal("LibID unstable")
	}
}

func TestSubtitleIndex(t *testing.T) {
	fid, idx, ok := SubtitleIndex("123/Subtitles/2/Stream.vtt")
	if !ok || fid != "123" || idx != "2" {
		t.Fatalf("got %q %q %v", fid, idx, ok)
	}
	if _, _, ok := SubtitleIndex("123/Stream.vtt"); ok {
		t.Fatal("short tail accepted")
	}
}

func TestTokenFromRequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/emby/Users", nil)
	r.Header.Set("X-Emby-Token", "tok-header")
	if got := TokenFromRequest(r); got != "tok-header" {
		t.Fatalf("header token = %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/emby/Users?api_key=tok-query", nil)
	if got := TokenFromRequest(r); got != "tok-query" {
		t.Fatalf("query token = %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/emby/Users", nil)
	r.Header.Set("X-Emby-Authorization", `MediaBrowser Client="x", Token="tok-auth"`)
	if got := TokenFromRequest(r); got != "tok-auth" {
		t.Fatalf("auth header token = %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/emby/Users", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "tok-cookie"})
	if got := TokenFromRequest(r); got != "tok-cookie" {
		t.Fatalf("cookie token = %q", got)
	}
}

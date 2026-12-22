package assets

import "testing"

func TestParseRange(t *testing.T) {
	cases := []struct {
		hdr  string
		size int64
		s, e int64
		code int
	}{
		{"", 100, 0, 99, 200},
		{"items=0-", 100, 0, 99, 200},
		{"bytes=0-", 100, 0, 99, 206},
		{"bytes=10-19", 100, 10, 19, 206},
		{"bytes=90-200", 100, 90, 99, 206},
		{"bytes=-10", 100, 90, 99, 206},
		{"bytes=-500", 100, 0, 99, 206},
		{"bytes=abc-", 100, 0, 99, 200},
		{"bytes=100-", 100, 100, 99, 416},
		{"bytes=50-40", 100, 50, 40, 416},
		{"bytes=0-10, 20-30", 100, 0, 10, 206},
	}
	for _, c := range cases {
		s, e, code := ParseRange(c.hdr, c.size)
		if s != c.s || e != c.e || code != c.code {
			t.Fatalf("ParseRange(%q,%d) = %d,%d,%d want %d,%d,%d", c.hdr, c.size, s, e, code, c.s, c.e, c.code)
		}
	}
}

func TestContentTypes(t *testing.T) {
	if AssetContentType("a.js") != "application/javascript; charset=utf-8" || AssetContentType("a.bin") != "application/octet-stream" {
		t.Fatal("asset content type mismatch")
	}
	if DistContentType("x.woff2") != "font/woff2" || DistContentType("x.css") != "text/css; charset=utf-8" || DistContentType("x.zzz") != "application/octet-stream" {
		t.Fatal("dist content type mismatch")
	}
	if FileContentType("/a/b.mp4", "video/mp4") == "video/mp4" && FileContentType("/a/b.unknownext", "video/mp4") != "video/mp4" {
		t.Fatal("file content type fallback mismatch")
	}
}

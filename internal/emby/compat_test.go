package emby

import "testing"

func TestNormalizePath(t *testing.T) {
	cases := []struct {
		in      string
		out     string
		embyReq bool
	}{
		{"/emby/Items/1", "/Items/1", true},
		{"/emby//emby/System/Info", "/System/Info", true},
		{"/EMBY", "/", true},
		{"/Items", "/Items", true},
		{"/users/abc", "/users/abc", true},
		{"/web/index.html", "/web/index.html", true},
		{"/api/home/latest", "/api/home/latest", false},
		{"/embyx/foo", "/embyx/foo", false},
		{"/sessions", "/sessions", false},
	}
	for _, c := range cases {
		out, ok := NormalizePath(c.in)
		if out != c.out || ok != c.embyReq {
			t.Fatalf("NormalizePath(%q) = %q,%v want %q,%v", c.in, out, ok, c.out, c.embyReq)
		}
	}
}

func TestPublicPath(t *testing.T) {
	if !PublicPath("/") || !PublicPath("/System/Ping") || !PublicPath("/users/authenticatebyname") || !PublicPath("/web/index.html") {
		t.Fatal("expected public paths")
	}
	if PublicPath("/items") || PublicPath("/users") || PublicPath("/system/info") {
		t.Fatal("unexpected public path")
	}
}

func TestCORSOriginAllowed(t *testing.T) {
	if CORSOriginAllowed("", "h") {
		t.Fatal("empty origin allowed")
	}
	if !CORSOriginAllowed("emby-local://app", "h") || !CORSOriginAllowed("http://h", "h") || !CORSOriginAllowed("https://h", "h") {
		t.Fatal("allowed origins rejected")
	}
	if CORSOriginAllowed("http://evil", "h") || CORSOriginAllowed("https://h.evil", "h") {
		t.Fatal("foreign origin allowed")
	}
}

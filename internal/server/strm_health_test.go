package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestMediaHeaderLooksValid(t *testing.T) {
	cases := []struct {
		name string
		b    []byte
		want bool
	}{
		{"mp4", []byte{0, 0, 0, 0x1c, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, true},
		{"mkv", []byte{0x1a, 0x45, 0xdf, 0xa3, 0x01, 0x02, 0x03, 0x04}, true},
		{"ts", []byte{0x47, 0x40, 0x00, 0x10, 0, 0, 0, 0}, true},
		{"flv", []byte{'F', 'L', 'V', 1, 5, 0, 0, 0}, true},
		{"zeros", make([]byte, 64), false},
		{"garbage", []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, false},
		{"short", []byte{0, 0, 0}, false},
	}
	for _, c := range cases {
		if got := mediaHeaderLooksValid(c.b); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestStrmBadSource(t *testing.T) {
	srv := newRBACTestServer(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/zeros":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(make([]byte, 64))
		case "/mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte{0, 0, 0, 0x1c, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'})
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	dir := t.TempDir()
	badFile := filepath.Join(dir, "bad.strm")
	goodFile := filepath.Join(dir, "good.strm")
	if err := os.WriteFile(badFile, []byte(up.URL+"/zeros\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goodFile, []byte(up.URL+"/mp4\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if bad, reason := srv.strmBadSource(badFile); !bad || reason == "" {
		t.Fatalf("bad.strm: bad=%v reason=%q", bad, reason)
	}
	if bad, reason := srv.strmBadSource(goodFile); bad {
		t.Fatalf("good.strm marked bad: %q", reason)
	}
}

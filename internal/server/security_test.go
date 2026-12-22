package server

import (
	"mma/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestAllowedMediaFileRejectsEmptyRoot(t *testing.T) {
	s := &Server{cfg: Config{}, cfgStore: config.NewStore("")}
	// With no configured roots, the old code resolved "" to the process cwd
	// (and an empty root to "/"), allowing arbitrary local files.
	if s.allowedMediaFile("/etc/passwd") {
		t.Fatal("empty config must not allow arbitrary local files")
	}
	if s.allowedMediaFile(filepath.Join(os.TempDir(), "anything.mp4")) {
		t.Fatal("empty config must not allow temp files")
	}
}

func TestAllowedMediaFileUsesConfiguredRoot(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "movie.mp4")
	if err := os.WriteFile(inside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{EmbyMediaHost: root}, cfgStore: config.NewStore("")}
	if !s.allowedMediaFile(inside) {
		t.Fatal("file under configured root should be allowed")
	}
	if s.allowedMediaFile(outside) {
		t.Fatal("file outside configured root must be rejected")
	}
}

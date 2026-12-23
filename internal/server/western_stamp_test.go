package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWesternGapStateStampIgnoresStatusFile(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	status := filepath.Join(dir, "status.json")
	if err := os.WriteFile(state, []byte(`{"done":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, []byte(`{"queues":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{WesternStateFile: state, WesternStatusFile: status}}
	before := s.westernGapStateStamp()

	// Touching the live queue status must not invalidate the gap snapshot.
	if err := os.WriteFile(status, []byte(`{"queues":[1,2,3]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(status, future, future); err != nil {
		t.Fatal(err)
	}
	if after := s.westernGapStateStamp(); after != before {
		t.Fatalf("status change altered gap state stamp: %q -> %q", before, after)
	}

	// Processed-state changes still invalidate.
	if err := os.WriteFile(state, []byte(`{"done":["x"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(state, future, future); err != nil {
		t.Fatal(err)
	}
	if after := s.westernGapStateStamp(); after == before {
		t.Fatal("state change did not alter gap state stamp")
	}
}

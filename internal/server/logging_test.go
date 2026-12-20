package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteErrEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	writeErr(rec, 400, "bad input")
	if rec.Code != 400 {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["ok"] != false || body["error"] != "bad input" {
		t.Fatalf("body = %#v", body)
	}
}

func TestSlogWriterRoutesLevels(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	w := &slogWriter{}
	_, _ = w.Write([]byte("[error] boom\n"))
	_, _ = w.Write([]byte("[slow] GET /x\n"))
	_, _ = w.Write([]byte("plain line\n"))
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d: %q", len(lines), buf.String())
	}
	want := []string{"ERROR", "WARN", "INFO"}
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d not json: %v", i, err)
		}
		if rec["level"] != want[i] {
			t.Fatalf("line %d level = %v, want %s", i, rec["level"], want[i])
		}
	}
}

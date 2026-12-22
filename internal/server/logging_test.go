package server

import (
	"encoding/json"
	"net/http/httptest"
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

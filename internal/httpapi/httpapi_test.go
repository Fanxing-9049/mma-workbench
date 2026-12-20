package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWrapSetsRequestIDAndHeaders(t *testing.T) {
	var gotRID string
	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRID = RequestID(r.Context())
		WriteJSON(w, 200, map[string]any{"ok": true})
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if gotRID == "" || rec.Header().Get("X-Request-Id") != gotRID {
		t.Fatalf("rid mismatch: ctx=%q header=%q", gotRID, rec.Header().Get("X-Request-Id"))
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatal("security headers missing")
	}
}

func TestWriteJSONRawAndErr(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, 200, RawJSON(`{"a":1}`))
	if rec.Body.String() != `{"a":1}` {
		t.Fatalf("raw body = %q", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	WriteErr(rec, 400, "bad")
	var env map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env["ok"] != false || env["error"] != "bad" {
		t.Fatalf("envelope = %#v", env)
	}
}

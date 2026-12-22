package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestRequestHelpers(t *testing.T) {
	r := httptest.NewRequest("POST", "/x", strings.NewReader("{\"a\":1}"))
	if b, tooBig := ReadBody(r, 100); tooBig || len(b) == 0 {
		t.Fatalf("ReadBody b=%q tooBig=%v", b, tooBig)
	}
	r = httptest.NewRequest("POST", "/x", strings.NewReader("0123456789"))
	if _, tooBig := ReadBody(r, 3); !tooBig {
		t.Fatal("ReadBody should flag tooBig")
	}
	if m, ok := ParseJSONBody(nil); !ok || len(m) != 0 {
		t.Fatal("empty body should be empty object")
	}
	if _, ok := ParseJSONBody([]byte("not json")); ok {
		t.Fatal("bad json accepted")
	}
	if m, ok := ParseJSONBody([]byte(`{"ids":[1,2]}`)); !ok || m["ids"] == nil {
		t.Fatal("good json rejected")
	}
	if ParseLimit("", 30) != 30 || ParseLimit("abc", 30) != 30 || ParseLimit("12", 30) != 12 {
		t.Fatal("ParseLimit mismatch")
	}
	ids, ok := ParseIDList(map[string]any{"ids": []any{float64(3), "5"}})
	if !ok || len(ids) != 2 || ids[0] != 3 || ids[1] != 5 {
		t.Fatalf("ParseIDList ids=%v ok=%v", ids, ok)
	}
	if _, ok := ParseIDList(map[string]any{"ids": []any{"abc"}}); ok {
		t.Fatal("bad element accepted")
	}
	many := make([]any, 0, 250)
	for i := 0; i < 250; i++ {
		many = append(many, float64(i))
	}
	if ids, ok := ParseIDList(map[string]any{"ids": many}); !ok || len(ids) != 200 {
		t.Fatalf("cap ids=%d ok=%v", len(ids), ok)
	}
	if ids, ok := ParseIDList(map[string]any{"id": float64(9)}); !ok || len(ids) != 1 || ids[0] != 9 {
		t.Fatalf("single id ids=%v ok=%v", ids, ok)
	}
	if _, ok := ParseIDList(map[string]any{"ids": "bad"}); ok {
		t.Fatal("non-array ids accepted")
	}
	if ids, ok := ParseIDList(map[string]any{}); !ok || len(ids) != 0 {
		t.Fatal("empty request should give empty list")
	}
}

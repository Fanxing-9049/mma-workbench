package notify

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSanitizeAndSendText(t *testing.T) {
	if got := Sanitize("bad TOKEN here", "TOKEN"); got != "bad *** here" {
		t.Fatalf("sanitize = %q", got)
	}
	var gotPath, gotText string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = r.ParseForm()
		gotText = r.Form.Get("text")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer up.Close()
	if err := SendText("TOK", "42", "", up.URL, "<b>hi</b>"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/botTOK/sendMessage" || gotText != "<b>hi</b>" {
		t.Fatalf("path=%q text=%q", gotPath, gotText)
	}
	// Telegram error payload surfaces as an error with the token redacted.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":false,"description":"chat not found"}`))
	}))
	defer bad.Close()
	err := SendText("TOK", "42", "", bad.URL, "x")
	if err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Fatalf("err = %v", err)
	}
}

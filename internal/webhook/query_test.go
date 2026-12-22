package webhook

import (
	"net/url"
	"testing"
)

func TestLogFilterFromQuery(t *testing.T) {
	f := LogFilterFromQuery(url.Values{
		"level": {"error"}, "category": {"deliver"}, "action": {"notify"}, "ok": {"0"}, "q": {"x"},
		"since": {" 1700000000 "}, "until": {"-5"},
	})
	if f.Level != "error" || f.Category != "deliver" || f.Action != "notify" || f.Ok != "0" || f.Q != "x" {
		t.Fatalf("f=%+v", f)
	}
	if f.Since != 1700000000 || f.Until != 0 {
		t.Fatalf("since/until=%+v", f)
	}
	if g := LogFilterFromQuery(url.Values{"since": {"abc"}, "until": {"0"}}); g.Since != 0 || g.Until != 0 {
		t.Fatalf("bad times=%+v", g)
	}
}

func TestEndpointPayloads(t *testing.T) {
	out := EndpointPayloads([]Endpoint{
		{Name: "tg", URL: "https://x", Secret: "s3", Events: []string{"item.added"}, MinLevel: "info", Enabled: true},
		{Name: "none", URL: "https://y", Enabled: false},
	})
	if len(out) != 2 {
		t.Fatalf("out=%+v", out)
	}
	if out[0]["secret_set"] != true || out[1]["secret_set"] != false {
		t.Fatalf("secret_set=%v %v", out[0]["secret_set"], out[1]["secret_set"])
	}
	if _, leaked := out[0]["secret"]; leaked {
		t.Fatal("secret leaked into payload")
	}
	if out[0]["name"] != "tg" || out[0]["min_level"] != "info" || out[0]["enabled"] != true || out[1]["enabled"] != false {
		t.Fatalf("fields=%+v", out)
	}
}

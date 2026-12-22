package webhook

import "testing"

func TestEndpointMatches(t *testing.T) {
	ep := Endpoint{Name: "a", URL: "http://x", Enabled: true, MinLevel: "warn", Events: []string{"emby.*", "item"}}
	if !EndpointMatches(ep, "error", "emby", "emby.api_error") {
		t.Fatal("expected match on prefix")
	}
	if EndpointMatches(ep, "info", "emby", "emby.api_error") {
		t.Fatal("info below min level should not match")
	}
	if !EndpointMatches(ep, "warn", "item", "item.added") {
		t.Fatal("expected category match")
	}
	if EndpointMatches(ep, "warn", "config", "config.changed") {
		t.Fatal("unexpected match")
	}
	ep.Enabled = false
	if EndpointMatches(ep, "error", "emby", "emby.api_error") {
		t.Fatal("disabled endpoint must not match")
	}
}

func TestParseEndpointsDefaults(t *testing.T) {
	eps := ParseEndpoints(`[{"url":"http://a/hook","enabled":true},{"name":"b","url":" http://b ","min_level":"WARN","enabled":true}]`)
	if len(eps) != 2 {
		t.Fatalf("len=%d", len(eps))
	}
	if eps[0].Name != "endpoint-1" || eps[0].MinLevel != "info" || !eps[0].Enabled {
		t.Fatalf("ep0=%+v", eps[0])
	}
	if eps[1].Name != "b" || eps[1].URL != "http://b" || eps[1].MinLevel != "warn" {
		t.Fatalf("ep1=%+v", eps[1])
	}
}

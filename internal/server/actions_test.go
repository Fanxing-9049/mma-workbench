package server

import (
	"strings"
	"testing"
)

func TestMdcActions(t *testing.T) {
	e := newTestEnv(t, true)

	// restart batch
	code, r := e.postJSON("/api/action", map[string]any{"action": "restart", "ids": []int{1, 2}})
	if code != 200 || len(r["results"].([]any)) != 2 || len(r["failed"].([]any)) != 0 {
		t.Fatalf("restart: %d %v", code, r)
	}
	req, ok := e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/api/tasks/2/restart" })
	if !ok || req.Method != "POST" || req.Body != "{}" {
		t.Fatalf("restart request: %+v ok=%v", req, ok)
	}
	// stop single via id
	code, r = e.postJSON("/api/action", map[string]any{"action": "stop", "id": 3})
	if code != 200 || len(r["results"].([]any)) != 1 || numInt(r["results"].([]any)[0].(map[string]any)["id"]) != 3 {
		t.Fatalf("stop: %d %v", code, r)
	}
	if req, ok := e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/api/tasks/3/stop" }); !ok || req.Method != "POST" {
		t.Fatalf("stop request: %+v ok=%v", req, ok)
	}
	// delete
	code, r = e.postJSON("/api/action", map[string]any{"action": "delete", "ids": []int{1}})
	if code != 200 || numInt(r["deleted"]) != 1 || len(r["results"].([]any)) != 1 || len(r["failed"].([]any)) != 0 {
		t.Fatalf("delete: %d %v", code, r)
	}
	res0 := r["results"].([]any)[0].(map[string]any)
	if numInt(res0["deleted"]) != 1 || numInt(res0["code"]) != 200 {
		t.Fatalf("delete result: %v", res0)
	}
	if req, ok := e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/api/tasks/1" }); !ok || req.Method != "DELETE" {
		t.Fatalf("delete request: %+v ok=%v", req, ok)
	}
	// partial failure -> 207
	code, r = e.postJSON("/api/action", map[string]any{"action": "restart", "ids": []int{1, 999}})
	if code != 207 || len(r["failed"].([]any)) != 1 {
		t.Fatalf("restart partial: %d %v", code, r)
	}
	// retranslate / reorganize passthrough
	code, raw := e.postRaw("/api/action", map[string]any{"action": "retranslate", "ids": []int{1, 2}})
	if code != 200 || !strings.Contains(string(raw), `"path":"/api/tasks/retranslate"`) {
		t.Fatalf("retranslate: %d %s", code, raw)
	}
	if req, ok := e.up.lastReq(func(r upstreamReq) bool { return r.Path == "/api/tasks/retranslate" }); !ok || !strings.Contains(req.Body, `"task_ids":[1,2]`) {
		t.Fatalf("retranslate request: %+v ok=%v", req, ok)
	}
	code, raw = e.postRaw("/api/action", map[string]any{"action": "reorganize", "ids": []int{2}})
	if code != 200 || !strings.Contains(string(raw), `"path":"/api/tasks/reorganize"`) {
		t.Fatalf("reorganize: %d %s", code, raw)
	}
	// errors
	if code, r := e.postJSON("/api/action", map[string]any{"action": "restart", "ids": []int{}}); code != 400 || r["error"] != "no ids" {
		t.Fatalf("no ids: %d %v", code, r)
	}
	if code, r := e.postJSON("/api/action", map[string]any{"action": "bogus", "ids": []int{1}}); code != 400 || r["error"] != "unknown action" {
		t.Fatalf("unknown action: %d %v", code, r)
	}
	if code, r := e.postJSON("/api/action", map[string]any{"action": "restart", "ids": "x"}); code != 400 || r["error"] != "bad request" {
		t.Fatalf("bad ids: %d %v", code, r)
	}
}

func TestMdcActionsMdcDown(t *testing.T) {
	e := newTestEnv(t, true)
	e.srv.cfg.MdcAPI = "http://127.0.0.1:1"
	code, r := e.postJSON("/api/action", map[string]any{"action": "restart", "ids": []int{1}})
	if code != 207 {
		t.Fatalf("restart with mdc down: %d %v", code, r)
	}
	body := r["results"].([]any)[0].(map[string]any)["body"].(string)
	if !strings.Contains(body, "MDC 后端不可达") || numInt(r["results"].([]any)[0].(map[string]any)["code"]) != 502 {
		t.Fatalf("mdc down body: %v", r)
	}
	code, r = e.postJSON("/api/action", map[string]any{"action": "retranslate", "ids": []int{1}})
	if code != 502 {
		t.Fatalf("retranslate with mdc down: %d %v", code, r)
	}
}

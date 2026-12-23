package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mma/internal/catalog"
)

func TestGapWesternReadOnlyWorkbench(t *testing.T) {
	dir := t.TempDir()
	libRoot := filepath.Join(dir, "R+18", "大洋马")
	javRoot := filepath.Join(dir, "R+18", "JAV")
	writeTestFile(t, filepath.Join(javRoot, "JAV-001", "JAV-001.mp4"), "j")
	writeTestFile(t, filepath.Join(libRoot, "DorcelClub", "BaseA", "BaseA.mp4"), "a")
	writeTestFile(t, filepath.Join(libRoot, "DorcelClub", "BaseB", "BaseB.mp4"), "b")
	writeTestFile(t, filepath.Join(libRoot, "DorcelClub", "BaseC", "BaseC.mp4"), "c")
	writeTestFile(t, filepath.Join(libRoot, "DorcelClub", "BaseA", "poster.jpg"), "p")
	stateFile := filepath.Join(dir, "western_watch_state.json")
	writeTestFile(t, stateFile, `{"processed":{
	  "dir:1":{"status":"done","time":1797871521,"base":"BaseA","studio":"DorcelClub","title":"A"},
	  "dir:2":{"status":"failed","time":1797871522,"base":"BaseB","studio":"DorcelClub","error":"boom"}
	}}`)
	statusFile := filepath.Join(dir, "western_status.json")
	writeTestFile(t, statusFile, `{"updated_at":1797871600,"source_cid":"1","source_items":3,
	  "pending":[{"key":"dir:3","cid":"3","name":"BaseC","kind":"dir","status":"pending","ready":true}],
	  "retry":[{"key":"dir:2","cid":"2","name":"BaseB","kind":"dir","status":"failed","error":"boom","base":"BaseB","studio":"DorcelClub","time":1797871522,"next_retry_at":1797875122,"ready":false}],
	  "counts":{"pending":1,"retry":1,"ready":0}}`)

	cfgPath := filepath.Join(dir, "mma.yaml")
	cfgYAML := fmt.Sprintf(`server:
  host: 127.0.0.1
  port: 19333
storage:
  data_dir: %q
  catalog_db: %q
catalog:
  enabled: true
  watch: false
  skip_scan: false
integrations:
  western:
    enabled: true
    state_file: %q
    metadata_root: %q
libraries:
  - name: 洋马
    source: folder
    path: %q
  - name: JAV
    source: folder
    path: %q
`, filepath.Join(dir, "data"), filepath.Join(dir, "data", "mma_catalog.db"), stateFile, libRoot, libRoot, javRoot)
	writeTestFile(t, cfgPath, cfgYAML)
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	srv := New(cfg)
	srv.StartCatalog()
	if !srv.WaitCatalogReady(10 * time.Second) {
		t.Fatal("catalog bootstrap timed out")
	}
	t.Cleanup(func() { srv.Close() })

	// 洋马 is normally MDC-eligible by path, but a configured western library
	// must be removed from MDC eligibility.
	if !mdcEligibleLibrary("洋马", libRoot) {
		t.Fatal("test fixture: 洋马 should look MDC-eligible by path")
	}
	if c := srv.ensureCatalog(); c == nil || c.mdcLibEligible("洋马") {
		t.Fatal("western library 洋马 must not be MDC-eligible")
	}

	code, stats := getJSON(t, srv, "/api/gaps/stats")
	if code != 200 {
		t.Fatalf("stats: %d %v", code, stats)
	}
	if stats["western_enabled"] != true {
		t.Fatalf("western_enabled = %v", stats["western_enabled"])
	}
	wantInt := func(k string, want int64) {
		t.Helper()
		if got := catalog.GapInt(stats[k]); got != want {
			t.Fatalf("stats[%s] = %d, want %d (%v)", k, got, want, stats)
		}
	}
	wantInt("western_total", 3)
	wantInt("western_done", 1)
	wantInt("western_failed", 1)
	wantInt("western_problem", 1)
	wantInt("western_unknown", 1)
	wantInt("jav_total", 1)
	wantInt("mdc_unlinked", 1)

	code, queues := getJSON(t, srv, "/api/gaps/western/queues")
	if code != 200 || queues["enabled"] != true || queues["pending_available"] != true {
		t.Fatalf("western queues: %d %v", code, queues)
	}
	qc, _ := queues["counts"].(map[string]any)
	if catalog.GapInt(qc["pending"]) != 1 || catalog.GapInt(qc["retry"]) != 1 {
		t.Fatalf("western queue counts = %#v", queues["counts"])
	}
	qp, _ := queues["pending"].([]any)
	if len(qp) != 1 {
		t.Fatalf("western pending = %#v", queues["pending"])
	}
	qr, _ := queues["retry"].([]any)
	if len(qr) != 1 {
		t.Fatalf("western retry = %#v", queues["retry"])
	}
	if it, _ := qr[0].(map[string]any); it["status"] != "failed" || it["ready"] != false {
		t.Fatalf("western retry item = %#v", it)
	}

	code, failed := getJSON(t, srv, "/api/gaps/items?filter=western_failed&size=50")
	if code != 200 || catalog.GapInt(failed["total"]) != 1 {
		t.Fatalf("western_failed: %d %v", code, failed)
	}
	items, _ := failed["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("western_failed items = %#v", failed["items"])
	}
	it, _ := items[0].(map[string]any)
	if it["western_lib"] != true || it["western_state"] != "failed" || it["western_error"] != "boom" {
		t.Fatalf("western failed item = %#v", it)
	}
	if it["mdc_lib"] != false {
		t.Fatalf("western item should not be mdc_lib: %#v", it)
	}
	if code, resp := postJSON(t, srv, "/api/emby/action", map[string]any{"id": it["id"], "action": "mdc_add"}); code != 409 {
		t.Fatalf("western mdc_add should be 409, got %d %v", code, resp)
	}

	code, unknown := getJSON(t, srv, "/api/gaps/items?filter=western_unknown&size=50")
	if code != 200 || catalog.GapInt(unknown["total"]) != 1 {
		t.Fatalf("western_unknown: %d %v", code, unknown)
	}
	code, missing := getJSON(t, srv, "/api/gaps/items?filter=western_missing&size=50")
	if code != 200 || catalog.GapInt(missing["total"]) != 3 {
		t.Fatalf("western_missing: %d %v", code, missing)
	}
	code, unlinked := getJSON(t, srv, "/api/gaps/items?filter=mdc_unlinked&size=50")
	if code != 200 || catalog.GapInt(unlinked["total"]) != 1 {
		t.Fatalf("mdc_unlinked should only contain JAV: %d %v", code, unlinked)
	}
	ul, _ := unlinked["items"].([]any)
	if len(ul) != 1 {
		t.Fatalf("mdc_unlinked items = %#v", unlinked["items"])
	}
	if ji, _ := ul[0].(map[string]any); ji["mdc_lib"] != true || ji["western_lib"] != false || ji["lib"] != "JAV" {
		t.Fatalf("JAV item state wrong: %#v", ji)
	}
}

func TestWesternQueuesFallbackFromState(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "western_watch_state.json")
	writeTestFile(t, state, `{"processed":{
	  "dir:1":{"status":"done","time":10,"base":"A"},
	  "dir:2":{"status":"failed","time":1797871522,"base":"B","studio":"DorcelClub","error":"boom"}
	}}`)
	s := New(Config{WesternEnabled: true, WesternStateFile: state, WesternRetryFailedS: 3600})
	q := s.westernQueues()
	if q["enabled"] != true || q["pending_available"] != false {
		t.Fatalf("fallback queues = %#v", q)
	}
	retry, _ := q["retry"].([]westernQueueItem)
	if len(retry) != 1 || retry[0].Key != "dir:2" || retry[0].Status != "failed" {
		t.Fatalf("fallback retry = %#v", q["retry"])
	}
	if _, ok := q["status_error"]; !ok {
		t.Fatalf("expected status_error in fallback: %#v", q)
	}
}

func TestWesternIndexMatchNestedStudio(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	if err := os.WriteFile(state, []byte(`{"processed":{"dir:1":{"status":"done","time":10,"base":"abc","studio":"DorcelClub"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := New(Config{WesternEnabled: true, WesternStateFile: state})
	idx := s.loadWesternIndex()
	if info, ok := idx.match("洋马", "DorcelClub/abc"); !ok || info.Status != "done" {
		t.Fatalf("nested match = %+v ok=%v", info, ok)
	}
	if info, ok := idx.match("DorcelClub", "abc"); !ok || info.Status != "done" {
		t.Fatalf("studio match = %+v ok=%v", info, ok)
	}
}

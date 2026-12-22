package config

import (
	"path/filepath"
	"testing"
)

func TestUpdateSystemAndPayload(t *testing.T) {
	st := NewStore(filepath.Join(t.TempDir(), "mma.json"))
	req := map[string]any{
		"emby_url": "http://127.0.0.1:8096", "catalog_watch": "true",
		"tg_token": "", "tg_chat_id": "123", "webhook_inbound_token": "tok",
		"notify_enabled": "1",
	}
	res, err := UpdateSystem(st, req, `[{"url":"http://x","secret":"s"}]`, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.WatchChanged || !res.WatchVal {
		t.Fatalf("watch res=%+v", res)
	}
	for _, k := range res.Keys {
		if k == "tg_token" {
			t.Fatal("empty tg_token must be ignored")
		}
	}
	snap := SysSnapshot(st)
	if snap["emby_url"] != "http://127.0.0.1:8096" || snap["catalog_watch"] != "1" || snap["tg_chat_id"] != "123" {
		t.Fatalf("snap=%v", snap)
	}
	if snap["webhook_inbound_token"] != "tok" {
		t.Fatalf("token missing: %v", snap)
	}
	res2, _ := UpdateSystem(st, map[string]any{"webhook_inbound_token_clear": "1", "catalog_watch": "0"}, "", false)
	if !res2.WatchChanged || res2.WatchVal {
		t.Fatalf("watch clear res=%+v", res2)
	}
	if _, ok := SysSnapshot(st)["webhook_inbound_token"]; ok {
		t.Fatal("token not cleared")
	}
	cfg := Config{EmbyURL: "http://e", PathMap: []PathMapEntry{{Container: "/av1", Host: "/h/"}}, Disks: []DiskEntry{{Name: "d", Host: "/d"}}}
	pl := cfg.SystemPayload(st, "0", []any{})
	if pl["path_map"] != "/av1=/h" || pl["disks"] != "d=/d" || pl["tg_token_set"] != false || pl["webhook_inbound_token_set"] != false {
		t.Fatalf("payload=%v", pl)
	}
	if pl["catalog_watch"] != "0" {
		t.Fatalf("payload watch=%v", pl["catalog_watch"])
	}
}

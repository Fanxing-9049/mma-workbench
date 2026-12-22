package emby

import "testing"

func TestVirtualFolders(t *testing.T) {
	out := VirtualFolders([]VirtualFolder{{Name: "电影", PublicID: "p1", CollectionType: "movies", Path: "/m"}})
	if len(out) != 1 {
		t.Fatalf("len = %d", len(out))
	}
	v := out[0]
	if v["Name"] != "电影" || v["Id"] != "lib_p1" || v["ItemId"] != "lib_p1" || v["CollectionType"] != "movies" {
		t.Fatalf("unexpected folder: %#v", v)
	}
	locs, _ := v["Locations"].([]string)
	if len(locs) != 1 || locs[0] != "/m" {
		t.Fatalf("locations = %#v", v["Locations"])
	}
	if empty := VirtualFolders(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("empty should be non-nil empty slice: %#v", empty)
	}
}

func TestDisplayPreferences(t *testing.T) {
	p := DisplayPreferences("uid1", "")
	if p["Id"] != "uid1" || p["SortBy"] != "SortName" || p["PrimaryImageWidth"] != 155 || p["ShowBackdrop"] != true {
		t.Fatalf("unexpected prefs: %#v", p)
	}
	if _, ok := p["Client"]; ok {
		t.Fatalf("client should be omitted when empty")
	}
	if _, ok := p["CustomPrefs"].(map[string]any); !ok {
		t.Fatalf("CustomPrefs missing")
	}
	p2 := DisplayPreferences("uid2", "Emby Theater")
	if p2["Client"] != "Emby Theater" {
		t.Fatalf("client = %v", p2["Client"])
	}
}

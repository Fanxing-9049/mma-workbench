package server

import (
	"mma/internal/catalog"
	"mma/internal/gaps"
	"path/filepath"
	"testing"
)

func TestEpisodePlotIndexedAndCounted(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	show := filepath.Join(libRoot, "测试剧集A")
	writeTestFile(t, filepath.Join(show, "S01E01.nfo"), `<episodedetails>
  <title>第一集</title>
  <plot>第一集简介</plot>
</episodedetails>`)
	var pub string
	if err := srv.cat.db.QueryRow("select public_id from item where rel_dir='测试剧集A' limit 1").Scan(&pub); err != nil {
		t.Fatal(err)
	}
	if !srv.cat.rescanItem(pub) {
		t.Fatal("rescanItem failed")
	}
	var plot, title string
	if err := srv.cat.db.QueryRow(`select coalesce(ep_title,''), coalesce(ep_plot,'') from media_file
		where item_id=(select id from item where public_id=?) and rel_path like '%S01E01%'`, pub).Scan(&title, &plot); err != nil {
		t.Fatal(err)
	}
	if title != "第一集" || plot != "第一集简介" {
		t.Fatalf("episode meta not indexed: title=%q plot=%q", title, plot)
	}
	stats := catalog.ComputeGapStats(srv.cat.db, nil)
	if gaps.StatInt(stats, "episode_total") != 2 || gaps.StatInt(stats, "no_ep_plot") != 1 || gaps.StatInt(stats, "items_no_ep_plot") != 1 {
		t.Fatalf("stats: %v", stats)
	}
	out := srv.gapItems("", "ep_plot", "", 1, 10)
	if gaps.StatInt(out, "total") != 1 {
		t.Fatalf("ep_plot filter total: %v", out)
	}
	items, _ := out["items"].([]map[string]any)
	if len(items) != 1 || gaps.StatInt(items[0], "ep_count") != 2 || gaps.StatInt(items[0], "ep_no_plot") != 1 || items[0]["name"] != "测试剧集A" {
		t.Fatalf("ep_plot item row: %v", out["items"])
	}
	d := srv.catalogDetail(pub, "default")
	vs, _ := d["versions"].([]map[string]any)
	found := false
	for _, v := range vs {
		if v["episode_title"] == "第一集" && v["plot"] == "第一集简介" {
			found = true
		}
	}
	if !found {
		t.Fatalf("detail missing episode meta: %v", vs)
	}
}

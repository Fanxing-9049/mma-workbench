package server

import "testing"

func TestCatalogDetailMultiPartMovieUsesPartLabels(t *testing.T) {
	srv, _ := setupCatalogTestServer(t, false)
	c := srv.cat
	var libID int64
	if err := c.db.QueryRow("select id from library limit 1").Scan(&libID); err != nil {
		t.Fatalf("library: %v", err)
	}
	pub := "partmovie0001"
	res, err := c.db.Exec("insert into item(public_id,library_id,rel_dir,title,deleted_at,series_key) values(?,?,?,?,0,?)", pub, libID, "Couture 5", "Couture 5", "couture 5")
	if err != nil {
		t.Fatalf("insert item: %v", err)
	}
	iid, _ := res.LastInsertId()
	for i := 1; i <= 5; i++ {
		rel := "Couture 5 cd" + string(rune('0'+i)) + ".strm"
		if _, err := c.db.Exec("insert into media_file(item_id,rel_path,host_path,kind,size,is_primary,version_label) values(?,?,?,?,?,?,?)", iid, rel, "/tmp/"+rel, "strm", 101, boolInt(i == 1), "默认"); err != nil {
			t.Fatalf("insert file %s: %v", rel, err)
		}
	}
	d := srv.catalogDetail(pub, "")
	if d == nil {
		t.Fatal("detail nil")
	}
	if ep, _ := d["episode_mode"].(bool); ep {
		t.Fatalf("episode_mode=%v, want false", d["episode_mode"])
	}
	if pm, _ := d["part_mode"].(bool); !pm {
		t.Fatalf("part_mode=%v, want true", d["part_mode"])
	}
	vs, _ := d["versions"].([]map[string]any)
	if len(vs) != 5 {
		t.Fatalf("versions=%d", len(vs))
	}
	for i, v := range vs {
		want := "cd" + string(rune('1'+i))
		if v["label"] != want {
			t.Fatalf("v[%d].label=%v want %s", i, v["label"], want)
		}
		if v["part"] != i+1 || v["season"] != 1 || v["episode"] != i+1 {
			t.Fatalf("v[%d] routing fields part=%v season=%v episode=%v", i, v["part"], v["season"], v["episode"])
		}
		if _, ok := v["episode_code"]; ok {
			t.Fatalf("v[%d] should not have episode_code: %v", i, v["episode_code"])
		}
		if v["file_id"] == nil {
			t.Fatalf("v[%d] missing file_id", i)
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbyActionMdcAdd(t *testing.T) {
	srv, libRoot := setupCatalogTestServer(t, false)
	if _, err := srv.cat.db.Exec("update library set name='A', root_path='/av1/R+18/JAV/A', host_root=? where id=(select id from library limit 1)", libRoot); err != nil {
		t.Fatal(err)
	}
	var pub string
	if err := srv.cat.db.QueryRow("select public_id from item where rel_dir='测试剧集A' limit 1").Scan(&pub); err != nil {
		t.Fatal(err)
	}
	mdcDB := filepath.Join(t.TempDir(), "mdc_ng.db")
	writeTestFile(t, mdcDB, "")
	var gotBody map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/api/manual-jobs" {
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &gotBody)
			w.WriteHeader(200)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/api/manual-jobs" {
			_, _ = w.Write([]byte(`{"data":[{"id":77,"source_pathes":"[]"}],"num_pages":1,"total_count":1}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer up.Close()
	srv.cfg.MdcAPI = up.URL
	srv.cfg.MdcDB = mdcDB
	srv.cfg.PathMap = []PathMapEntry{{Container: "/av1/", Host: filepath.ToSlash(libRoot) + "/"}}
	srv.setFeatures(Features{Mdc: true})

	body := `{"id":"` + pub + `","action":"mdc_add"}`
	req := httptest.NewRequest("POST", "/api/emby/action", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("mdc_add status %d body %s", w.Code, w.Body.String())
	}
	if numInt(gotBody["link_mode"]) != 3 || gotBody["target_folder"] != "" || gotBody["job_mode"] != "scrape" || gotBody["metadata_dir_mode"] != "in_place" {
		t.Fatalf("payload: %v", gotBody)
	}
	ps, _ := gotBody["pathes"].([]any)
	if len(ps) == 0 || !strings.HasPrefix(ps[0].(string), "/av1/") {
		t.Fatalf("pathes: %v", gotBody["pathes"])
	}
	var resp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if numInt(resp["job_id"]) != 77 {
		t.Fatalf("job_id: %v", resp)
	}
	_ = os.Remove(mdcDB)
}

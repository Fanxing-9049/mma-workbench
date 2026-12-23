package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"mma/internal/catalog"
)

func (s *Server) mdcCall(method, path string, payload any) (int, string) {
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, strings.TrimRight(s.cfgSnap().MdcAPI, "/")+path, body)
	if err != nil {
		return 502, `{"error":"bad mdc url"}`
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		s.emit("error", "mdc", "mdc.unreachable", "MDC 后端不可达: "+err.Error(), map[string]any{"method": method, "path": path})
		b, _ := json.Marshal(map[string]any{"error": "MDC 后端不可达: " + err.Error()})
		return 502, string(b)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (s *Server) mdcTaskIDForItem(pub string) (int64, string, string) {
	c := s.catUsable()
	if c == nil {
		return 0, "", "item not found"
	}
	rows := c.queryMaps(`select mf.host_path from item i join media_file mf on mf.item_id=i.id
		where i.public_id=? order by mf.is_primary desc, mf.id limit 1`, pub)
	if len(rows) == 0 {
		return 0, "", "item has no media file"
	}
	hp := catalog.GapStr(rows[0]["host_path"])
	if hp == "" {
		return 0, "", "item has no media file"
	}
	rel := gapRelFromTarget(hp)
	if rel == "" {
		return 0, "", "没有匹配到 MDC 任务"
	}
	db, err := s.mdcDB()
	if err != nil {
		return 0, "", "没有匹配到 MDC 任务"
	}
	rows, err = queryMaps(db, "select id,target_path from task where target_path like ? order by id desc limit 1", "%/"+rel+"/%")
	if err != nil || len(rows) == 0 {
		return 0, "", "没有匹配到 MDC 任务"
	}
	id := catalog.GapInt(rows[0]["id"])
	return id, catalog.GapStr(rows[0]["target_path"]), ""
}

func (s *Server) handleGapBatchRestart(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	lib := catalog.GapStr(req["lib"])
	filter := catalog.GapStr(req["filter"])
	if filter == "" {
		filter = "mdc_failed"
	}
	if s.westernLibrary(lib) || strings.HasPrefix(filter, "western_") {
		writeErr(w, 400, "欧美库只读，不支持 MDC 批量重刮")
		return
	}
	q := catalog.GapStr(req["q"])
	limit := int(catalog.GapInt(req["limit"]))
	if limit <= 0 {
		limit = 50
	}
	dryRun := req["dry_run"] == true
	job, code, msg := s.gaps.StartBatch(lib, filter, q, limit, dryRun)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, job)
}

func (s *Server) handleGapBatchEpisodes(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	lib := catalog.GapStr(req["lib"])
	filter := catalog.GapStr(req["filter"])
	if s.westernLibrary(lib) || strings.HasPrefix(filter, "western_") {
		writeErr(w, 400, "欧美库只读，不支持批量操作")
		return
	}
	q := catalog.GapStr(req["q"])
	limit := int(catalog.GapInt(req["limit"]))
	job, code, msg := s.gaps.StartEpisodeBatch(lib, filter, q, limit)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, job)
}

func (s *Server) handleGapBatchTmdb(w http.ResponseWriter, r *http.Request) {
	body, tooBig := readBody(r, 65536)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	lib := catalog.GapStr(req["lib"])
	filter := catalog.GapStr(req["filter"])
	if s.westernLibrary(lib) || strings.HasPrefix(filter, "western_") {
		writeErr(w, 400, "欧美库只读，不支持批量操作")
		return
	}
	q := catalog.GapStr(req["q"])
	limit := int(catalog.GapInt(req["limit"]))
	job, code, msg := s.gaps.StartTMDDBatch(lib, filter, q, limit)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, job)
}

func (s *Server) handleGapBatchStatus(w http.ResponseWriter, r *http.Request) {
	id := firstOr(r.URL.Query(), "id", "")
	if id != "" {
		j, ok := s.gaps.BatchSnapshot(id)
		if !ok {
			writeErr(w, 404, "job not found")
			return
		}
		writeJSON(w, 200, j)
		return
	}
	writeJSON(w, 200, map[string]any{"jobs": s.gaps.BatchList()})
}

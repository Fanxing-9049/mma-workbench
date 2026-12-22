package server

import (
	"encoding/json"
	"fmt"
	"io"
	"mma/internal/catalog"
	"mma/internal/store"
	"net/http"
	"strings"
	"sync"
	"time"
)

type gapBatchItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Num        string `json:"num"`
	MDCId      int64  `json:"mdc_id,omitempty"`
	Action     string `json:"action"`
	Reason     string `json:"reason,omitempty"`
	TaskStatus int    `json:"task_status,omitempty"`
	StartedAt  int64  `json:"started_at,omitempty"`
	FinishedAt int64  `json:"finished_at,omitempty"`
}

type gapBatchJob struct {
	ID         string         `json:"id"`
	Lib        string         `json:"lib"`
	Filter     string         `json:"filter"`
	Q          string         `json:"q"`
	Limit      int            `json:"limit"`
	Matched    int            `json:"matched"`
	DryRun     bool           `json:"dry_run"`
	Status     string         `json:"status"`
	Total      int            `json:"total"`
	Done       int            `json:"done"`
	Running    int            `json:"running"`
	Submitted  int            `json:"submitted"`
	Rescanned  int            `json:"rescanned"`
	Skipped    int            `json:"skipped"`
	Failed     int            `json:"failed"`
	StartedAt  int64          `json:"started_at"`
	FinishedAt int64          `json:"finished_at"`
	Items      []gapBatchItem `json:"items"`
	Error      string         `json:"error,omitempty"`
}

func gapBatchSnapshotLocked(j *gapBatchJob) gapBatchJob {
	cp := *j
	cp.Items = append([]gapBatchItem(nil), j.Items...)
	return cp
}

func (s *Server) gapBatchUpdate(id string, fn func(*gapBatchJob)) {
	s.gap.batchMu.Lock()
	defer s.gap.batchMu.Unlock()
	if j := s.gap.batchJobs[id]; j != nil {
		fn(j)
	}
}

func (s *Server) gapBatchPruneLocked() {
	const keep = 20
	for len(s.gap.batchOrder) > keep {
		old := s.gap.batchOrder[0]
		if j := s.gap.batchJobs[old]; j != nil && j.Status == "running" {
			return
		}
		delete(s.gap.batchJobs, old)
		s.gap.batchOrder = s.gap.batchOrder[1:]
	}
}

func gapBatchStatusOf(it map[string]any) (int, bool) {
	if it["mdc_status"] == nil || catalog.GapStr(it["mdc_status"]) == "" {
		return 0, false
	}
	return int(catalog.GapInt(it["mdc_status"])), true
}

func (s *Server) mdcCall(method, path string, payload any) (int, string) {
	var body io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, strings.TrimRight(s.cfg.MdcAPI, "/")+path, body)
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

func (s *Server) gapStartBatch(lib, filter, q string, limit int, dryRun bool) (gapBatchJob, int, string) {
	if !s.mdcEnabled() || s.cfg.MdcDB == "" {
		return gapBatchJob{}, 400, "MDCNG 未启用"
	}
	if filter == "" {
		filter = "mdc_failed"
	}
	switch filter {
	case "all", "poster", "overview", "any", "mdc_linked", "mdc_failed":
	default:
		return gapBatchJob{}, 400, "该筛选不支持批量重刮"
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	s.gap.batchMu.Lock()
	for _, id := range s.gap.batchOrder {
		if j := s.gap.batchJobs[id]; j != nil && j.Status == "running" &&
			j.Lib == lib && j.Filter == filter && j.Q == q {
			s.gap.batchMu.Unlock()
			return gapBatchJob{}, 409, "已有相同条件的批量任务进行中"
		}
	}
	s.gap.batchMu.Unlock()

	d := s.gapItems(lib, filter, q, 1, limit)
	raw, _ := d["items"].([]map[string]any)
	items := make([]gapBatchItem, 0, len(raw))
	for _, it := range raw {
		gi := gapBatchItem{ID: catalog.GapStr(it["id"]), Name: catalog.GapStr(it["name"]), Num: catalog.GapStr(it["num"])}
		if mid := catalog.GapInt(it["mdc_id"]); mid > 0 {
			gi.MDCId = mid
		}
		st, hasSt := gapBatchStatusOf(it)
		hp := catalog.GapStr(it["path"])
		switch {
		case catalog.GapStr(it["mdc_state"]) != "linked" || gi.MDCId == 0:
			gi.Action, gi.Reason = "skipped", "未关联 MDC 任务"
		case hasSt && (st == 0 || st == 1 || st == 3 || st == 4):
			gi.Action, gi.Reason = "skipped", "MDC 任务处理中"
		case hp == "" || !store.FileExists(hp):
			gi.Action, gi.Reason = "skipped", "源文件不存在"
		case dryRun:
			gi.Action = "planned"
		default:
			gi.Action = "queued"
		}
		items = append(items, gi)
	}
	s.gap.batchMu.Lock()
	if s.gap.batchJobs == nil {
		s.gap.batchJobs = map[string]*gapBatchJob{}
	}
	s.gap.batchSeq++
	id := fmt.Sprintf("b%d", time.Now().UnixNano())
	job := &gapBatchJob{
		ID: id, Lib: lib, Filter: filter, Q: q, Limit: limit,
		Matched: int(catalog.GapInt(d["total"])), DryRun: dryRun, Status: "done",
		Total: len(items), Items: items, StartedAt: time.Now().Unix(), FinishedAt: time.Now().Unix(),
	}
	if !dryRun {
		job.Status = "running"
		job.FinishedAt = 0
	}
	s.gap.batchJobs[id] = job
	s.gap.batchOrder = append(s.gap.batchOrder, id)
	s.gapBatchPruneLocked()
	cp := gapBatchSnapshotLocked(job)
	s.gap.batchMu.Unlock()
	if !dryRun {
		go s.gapRunBatch(id)
	}
	return cp, 200, ""
}

func (s *Server) gapRunBatch(id string) {
	s.gap.batchMu.Lock()
	j := s.gap.batchJobs[id]
	if j == nil {
		s.gap.batchMu.Unlock()
		return
	}
	items := append([]gapBatchItem(nil), j.Items...)
	s.gap.batchMu.Unlock()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range items {
		it := &items[i]
		if it.Action != "queued" {
			s.gapBatchUpdate(id, func(j *gapBatchJob) { j.Skipped++; j.Done++ })
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			tid, _, errMsg := s.mdcTaskIDForItem(it.ID)
			if tid == 0 {
				s.gapBatchUpdate(id, func(j *gapBatchJob) {
					it.Action, it.Reason = "failed", errMsg
					j.Failed++
					j.Done++
					j.Items = replaceBatchItem(j.Items, *it)
				})
				return
			}
			s.gapBatchUpdate(id, func(j *gapBatchJob) {
				it.MDCId = tid
				it.StartedAt = time.Now().Unix()
				j.Running++
				j.Items = replaceBatchItem(j.Items, *it)
			})
			code, text := s.mdcCall("POST", fmt.Sprintf("/api/tasks/%d/restart", tid), map[string]any{})
			s.gapBatchUpdate(id, func(j *gapBatchJob) {
				j.Running--
				j.Done++
				it.FinishedAt = time.Now().Unix()
				if code >= 400 {
					it.Action, it.Reason = "failed", fmt.Sprintf("MDC 返回 %d: %s", code, text)
					j.Failed++
				} else {
					it.Action = "rescanned"
					j.Submitted++
					j.Rescanned++
				}
				j.Items = replaceBatchItem(j.Items, *it)
			})
		}()
	}
	wg.Wait()
	s.gapBatchUpdate(id, func(j *gapBatchJob) {
		j.Status = "done"
		j.FinishedAt = time.Now().Unix()
	})
	s.gapCacheClear()
}

func replaceBatchItem(items []gapBatchItem, it gapBatchItem) []gapBatchItem {
	for i := range items {
		if items[i].ID == it.ID {
			items[i] = it
			return items
		}
	}
	return items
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
	q := catalog.GapStr(req["q"])
	limit := int(catalog.GapInt(req["limit"]))
	if limit <= 0 {
		limit = 50
	}
	dryRun := req["dry_run"] == true
	job, code, msg := s.gapStartBatch(lib, filter, q, limit, dryRun)
	if code != 200 {
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, 200, job)
}

func (s *Server) handleGapBatchStatus(w http.ResponseWriter, r *http.Request) {
	id := firstOr(r.URL.Query(), "id", "")
	s.gap.batchMu.Lock()
	defer s.gap.batchMu.Unlock()
	if id != "" {
		j := s.gap.batchJobs[id]
		if j == nil {
			writeErr(w, 404, "job not found")
			return
		}
		writeJSON(w, 200, gapBatchSnapshotLocked(j))
		return
	}
	out := make([]gapBatchJob, 0, len(s.gap.batchOrder))
	for i := len(s.gap.batchOrder) - 1; i >= 0; i-- {
		if j := s.gap.batchJobs[s.gap.batchOrder[i]]; j != nil {
			out = append(out, gapBatchSnapshotLocked(j))
		}
	}
	writeJSON(w, 200, map[string]any{"jobs": out})
}

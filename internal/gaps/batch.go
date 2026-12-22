package gaps

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"mma/internal/catalog"
)

// BatchItem is one row of a batch re-scrape job.
type BatchItem struct {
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

// BatchJob is a queued batch re-scrape of MDC-linked gap items.
type BatchJob struct {
	ID         string      `json:"id"`
	Kind       string      `json:"kind,omitempty"`
	Lib        string      `json:"lib"`
	Filter     string      `json:"filter"`
	Q          string      `json:"q"`
	Limit      int         `json:"limit"`
	Matched    int         `json:"matched"`
	DryRun     bool        `json:"dry_run"`
	Status     string      `json:"status"`
	Total      int         `json:"total"`
	Done       int         `json:"done"`
	Running    int         `json:"running"`
	Submitted  int         `json:"submitted"`
	Rescanned  int         `json:"rescanned"`
	Filled     int         `json:"filled,omitempty"`
	Skipped    int         `json:"skipped"`
	Failed     int         `json:"failed"`
	StartedAt  int64       `json:"started_at"`
	FinishedAt int64       `json:"finished_at"`
	Items      []BatchItem `json:"items"`
	Error      string      `json:"error,omitempty"`
}

func batchSnapshotLocked(j *BatchJob) BatchJob {
	cp := *j
	cp.Items = append([]BatchItem(nil), j.Items...)
	return cp
}

func (s *Service) batchUpdate(id string, fn func(*BatchJob)) {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	if j := s.batchJobs[id]; j != nil {
		fn(j)
	}
}

func (s *Service) batchPruneLocked() {
	const keep = 20
	for len(s.batchOrder) > keep {
		old := s.batchOrder[0]
		if j := s.batchJobs[old]; j != nil && j.Status == "running" {
			return
		}
		delete(s.batchJobs, old)
		s.batchOrder = s.batchOrder[1:]
	}
}

func batchStatusOf(it map[string]any) (int, bool) {
	if it["mdc_status"] == nil || catalog.GapStr(it["mdc_status"]) == "" {
		return 0, false
	}
	return int(catalog.GapInt(it["mdc_status"])), true
}

// StartBatch validates the request, snapshots the candidate items and (unless
// dryRun) launches the async rescan worker.
func (s *Service) StartBatch(lib, filter, q string, limit int, dryRun bool) (BatchJob, int, string) {
	if s.deps.MdcEnabled != nil && !s.deps.MdcEnabled() {
		return BatchJob{}, 400, "MDCNG 未启用"
	}
	if filter == "" {
		filter = "mdc_failed"
	}
	switch filter {
	case "all", "poster", "overview", "any", "mdc_linked", "mdc_failed":
	default:
		return BatchJob{}, 400, "该筛选不支持批量重刮"
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	s.batchMu.Lock()
	for _, id := range s.batchOrder {
		if j := s.batchJobs[id]; j != nil && j.Status == "running" &&
			j.Lib == lib && j.Filter == filter && j.Q == q {
			s.batchMu.Unlock()
			return BatchJob{}, 409, "已有相同条件的批量任务进行中"
		}
	}
	s.batchMu.Unlock()

	d := s.Items(lib, filter, q, 1, limit)
	raw, _ := d["items"].([]map[string]any)
	items := make([]BatchItem, 0, len(raw))
	for _, it := range raw {
		gi := BatchItem{ID: catalog.GapStr(it["id"]), Name: catalog.GapStr(it["name"]), Num: catalog.GapStr(it["num"])}
		if mid := catalog.GapInt(it["mdc_id"]); mid > 0 {
			gi.MDCId = mid
		}
		st, hasSt := batchStatusOf(it)
		hp := catalog.GapStr(it["path"])
		exists := hp != ""
		if exists && s.deps.FileExists != nil {
			exists = s.deps.FileExists(hp)
		}
		switch {
		case catalog.GapStr(it["mdc_state"]) != "linked" || gi.MDCId == 0:
			gi.Action, gi.Reason = "skipped", "未关联 MDC 任务"
		case hasSt && (st == 0 || st == 1 || st == 3 || st == 4):
			gi.Action, gi.Reason = "skipped", "MDC 任务处理中"
		case !exists:
			gi.Action, gi.Reason = "skipped", "源文件不存在"
		case dryRun:
			gi.Action = "planned"
		default:
			gi.Action = "queued"
		}
		items = append(items, gi)
	}
	s.batchMu.Lock()
	if s.batchJobs == nil {
		s.batchJobs = map[string]*BatchJob{}
	}
	s.batchSeq++
	id := fmt.Sprintf("b%d", time.Now().UnixNano())
	job := &BatchJob{
		ID: id, Lib: lib, Filter: filter, Q: q, Limit: limit,
		Matched: int(catalog.GapInt(d["total"])), DryRun: dryRun, Status: "done",
		Total: len(items), Items: items, StartedAt: time.Now().Unix(), FinishedAt: time.Now().Unix(),
	}
	if !dryRun {
		job.Status = "running"
		job.FinishedAt = 0
	}
	s.batchJobs[id] = job
	s.batchOrder = append(s.batchOrder, id)
	s.batchPruneLocked()
	cp := batchSnapshotLocked(job)
	s.batchMu.Unlock()
	if !dryRun {
		go s.RunBatch(id)
	}
	return cp, 200, ""
}

// StartEpisodeBatch queues a manual TMDB episode-plot fill for gap items.
// Only non-MDC (mainstream) items are eligible; MDC items are skipped.
func (s *Service) StartEpisodeBatch(lib, filter, q string, limit int) (BatchJob, int, string) {
	if s.deps.EpisodeFill == nil {
		return BatchJob{}, 400, "TMDB 分集补全未启用"
	}
	if filter == "" {
		filter = "ep_plot"
	}
	if filter != "ep_plot" {
		return BatchJob{}, 400, "该筛选不支持批量补分集简介"
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	s.batchMu.Lock()
	for _, id := range s.batchOrder {
		if j := s.batchJobs[id]; j != nil && j.Status == "running" && j.Kind == "episodes" &&
			j.Lib == lib && j.Filter == filter && j.Q == q {
			s.batchMu.Unlock()
			return BatchJob{}, 409, "已有相同条件的批量补全任务进行中"
		}
	}
	s.batchMu.Unlock()

	d := s.Items(lib, filter, q, 1, limit)
	raw, _ := d["items"].([]map[string]any)
	items := make([]BatchItem, 0, len(raw))
	for _, it := range raw {
		gi := BatchItem{ID: catalog.GapStr(it["id"]), Name: catalog.GapStr(it["name"]), Num: catalog.GapStr(it["num"])}
		switch {
		case catalog.GapStr(it["mdc_state"]) != "non_mdc":
			gi.Action, gi.Reason = "skipped", "仅正经库可 TMDB 补全"
		case catalog.GapInt(it["ep_no_plot"]) <= 0:
			gi.Action, gi.Reason = "skipped", "无缺失分集简介"
		default:
			gi.Action = "queued"
		}
		items = append(items, gi)
	}
	s.batchMu.Lock()
	if s.batchJobs == nil {
		s.batchJobs = map[string]*BatchJob{}
	}
	s.batchSeq++
	id := fmt.Sprintf("e%d", time.Now().UnixNano())
	job := &BatchJob{
		ID: id, Kind: "episodes", Lib: lib, Filter: filter, Q: q, Limit: limit,
		Matched: int(catalog.GapInt(d["total"])), Status: "running",
		Total: len(items), Items: items, StartedAt: time.Now().Unix(),
	}
	s.batchJobs[id] = job
	s.batchOrder = append(s.batchOrder, id)
	s.batchPruneLocked()
	cp := batchSnapshotLocked(job)
	s.batchMu.Unlock()
	go s.RunEpisodeBatch(id)
	return cp, 200, ""
}

// StartTMDDBatch queues a manual TMDB metadata fill for gap items.
// Only non-MDC (mainstream) items are eligible; MDC items are skipped.
func (s *Service) StartTMDDBatch(lib, filter, q string, limit int) (BatchJob, int, string) {
	if s.deps.ItemScrape == nil {
		return BatchJob{}, 400, "TMDB 补全未启用"
	}
	switch filter {
	case "poster", "overview", "any":
	default:
		return BatchJob{}, 400, "该筛选不支持批量 TMDB 补全"
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	s.batchMu.Lock()
	for _, id := range s.batchOrder {
		if j := s.batchJobs[id]; j != nil && j.Status == "running" && j.Kind == "tmdb" &&
			j.Lib == lib && j.Filter == filter && j.Q == q {
			s.batchMu.Unlock()
			return BatchJob{}, 409, "已有相同条件的批量 TMDB 补全任务进行中"
		}
	}
	s.batchMu.Unlock()

	d := s.Items(lib, filter, q, 1, limit)
	raw, _ := d["items"].([]map[string]any)
	items := make([]BatchItem, 0, len(raw))
	for _, it := range raw {
		gi := BatchItem{ID: catalog.GapStr(it["id"]), Name: catalog.GapStr(it["name"]), Num: catalog.GapStr(it["num"])}
		if catalog.GapStr(it["mdc_state"]) != "non_mdc" {
			gi.Action, gi.Reason = "skipped", "仅正经库可 TMDB 补全"
		} else {
			gi.Action = "queued"
		}
		items = append(items, gi)
	}
	s.batchMu.Lock()
	if s.batchJobs == nil {
		s.batchJobs = map[string]*BatchJob{}
	}
	s.batchSeq++
	id := fmt.Sprintf("t%d", time.Now().UnixNano())
	job := &BatchJob{
		ID: id, Kind: "tmdb", Lib: lib, Filter: filter, Q: q, Limit: limit,
		Matched: int(catalog.GapInt(d["total"])), Status: "running",
		Total: len(items), Items: items, StartedAt: time.Now().Unix(),
	}
	s.batchJobs[id] = job
	s.batchOrder = append(s.batchOrder, id)
	s.batchPruneLocked()
	cp := batchSnapshotLocked(job)
	s.batchMu.Unlock()
	go s.RunTMDDBatch(id)
	return cp, 200, ""
}

// RunTMDDBatch fills missing show-level metadata from TMDB for a queued job.
func (s *Service) RunTMDDBatch(id string) {
	s.batchMu.Lock()
	j := s.batchJobs[id]
	if j == nil {
		s.batchMu.Unlock()
		return
	}
	items := append([]BatchItem(nil), j.Items...)
	s.batchMu.Unlock()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range items {
		it := &items[i]
		if it.Action != "queued" {
			s.batchUpdate(id, func(j *BatchJob) { j.Skipped++; j.Done++ })
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			filled, errMsg := s.deps.ItemScrape(it.ID)
			s.batchUpdate(id, func(j *BatchJob) {
				j.Done++
				it.FinishedAt = time.Now().Unix()
				if errMsg != "" {
					it.Action, it.Reason = "failed", errMsg
					j.Failed++
				} else if filled <= 0 {
					it.Action, it.Reason = "skipped", "无新增字段"
					j.Skipped++
				} else {
					it.Action, it.Reason = "filled", fmt.Sprintf("补全 %d 项", filled)
					j.Filled++
				}
				j.Items = replaceBatchItem(j.Items, *it)
			})
		}()
	}
	wg.Wait()
	s.batchUpdate(id, func(j *BatchJob) {
		j.Status = "done"
		j.FinishedAt = time.Now().Unix()
	})
	s.CacheClear()
}

// RunEpisodeBatch fills missing episode plots for a queued job.
func (s *Service) RunEpisodeBatch(id string) {
	s.batchMu.Lock()
	j := s.batchJobs[id]
	if j == nil {
		s.batchMu.Unlock()
		return
	}
	items := append([]BatchItem(nil), j.Items...)
	s.batchMu.Unlock()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range items {
		it := &items[i]
		if it.Action != "queued" {
			s.batchUpdate(id, func(j *BatchJob) { j.Skipped++; j.Done++ })
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			filled, errMsg := s.deps.EpisodeFill(it.ID)
			s.batchUpdate(id, func(j *BatchJob) {
				j.Done++
				it.FinishedAt = time.Now().Unix()
				if errMsg != "" {
					it.Action, it.Reason = "failed", errMsg
					j.Failed++
				} else if filled <= 0 {
					it.Action, it.Reason = "skipped", "未补到分集简介"
					j.Skipped++
				} else {
					it.Action, it.Reason = "filled", fmt.Sprintf("补全 %d 集", filled)
					j.Filled++
				}
				j.Items = replaceBatchItem(j.Items, *it)
			})
		}()
	}
	wg.Wait()
	s.batchUpdate(id, func(j *BatchJob) {
		j.Status = "done"
		j.FinishedAt = time.Now().Unix()
	})
	s.CacheClear()
}

// RunBatch restarts the matched MDC tasks for a queued job.
func (s *Service) RunBatch(id string) {
	s.batchMu.Lock()
	j := s.batchJobs[id]
	if j == nil {
		s.batchMu.Unlock()
		return
	}
	items := append([]BatchItem(nil), j.Items...)
	s.batchMu.Unlock()
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i := range items {
		it := &items[i]
		if it.Action != "queued" {
			s.batchUpdate(id, func(j *BatchJob) { j.Skipped++; j.Done++ })
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			tid, _, errMsg := s.deps.MdcTaskIDForItem(it.ID)
			if tid == 0 {
				s.batchUpdate(id, func(j *BatchJob) {
					it.Action, it.Reason = "failed", errMsg
					j.Failed++
					j.Done++
					j.Items = replaceBatchItem(j.Items, *it)
				})
				return
			}
			s.batchUpdate(id, func(j *BatchJob) {
				it.MDCId = tid
				it.StartedAt = time.Now().Unix()
				j.Running++
				j.Items = replaceBatchItem(j.Items, *it)
			})
			code, text := s.deps.MdcCall("POST", fmt.Sprintf("/api/tasks/%d/restart", tid), map[string]any{})
			s.batchUpdate(id, func(j *BatchJob) {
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
	s.batchUpdate(id, func(j *BatchJob) {
		j.Status = "done"
		j.FinishedAt = time.Now().Unix()
	})
	s.CacheClear()
}

func replaceBatchItem(items []BatchItem, it BatchItem) []BatchItem {
	for i := range items {
		if items[i].ID == it.ID {
			items[i] = it
			return items
		}
	}
	return items
}

// BatchSnapshot returns a copy of one job, if present.
func (s *Service) BatchSnapshot(id string) (BatchJob, bool) {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	j := s.batchJobs[id]
	if j == nil {
		return BatchJob{}, false
	}
	return batchSnapshotLocked(j), true
}

// BatchList returns all jobs newest-first.
func (s *Service) BatchList() []BatchJob {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	out := make([]BatchJob, 0, len(s.batchOrder))
	for i := len(s.batchOrder) - 1; i >= 0; i-- {
		if j := s.batchJobs[s.batchOrder[i]]; j != nil {
			out = append(out, batchSnapshotLocked(j))
		}
	}
	return out
}

// SeedBatchJob inserts a finished job (used by isolation tests).
func (s *Service) SeedBatchJob(id string) {
	s.batchMu.Lock()
	if s.batchJobs == nil {
		s.batchJobs = map[string]*BatchJob{}
	}
	s.batchJobs[id] = &BatchJob{ID: id, Status: "done"}
	s.batchMu.Unlock()
}

// BatchJobCount reports how many jobs are retained.
func (s *Service) BatchJobCount() int {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	return len(s.batchJobs)
}

var _ = strings.TrimSpace

package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// P2 批量重刮队列：最多 2 个并发 MDC 任务；每个任务结束后重扫对应 catalog 条目。
// 只处理已关联 MDC、源文件存在的条目；未关联 MDC 的条目始终跳过，不自动建任务。

type gapBatchItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Num        string `json:"num"`
	MDCId      int64  `json:"mdc_id,omitempty"`
	Action     string `json:"action"` // queued / waiting / rescanned / skipped / failed / planned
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
	Status     string         `json:"status"` // running / done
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

var gapBatchMu sync.Mutex
var gapBatchJobs = map[string]*gapBatchJob{}
var gapBatchOrder []string
var gapBatchSeq int64

func gapBatchSnapshotLocked(j *gapBatchJob) gapBatchJob {
	cp := *j
	cp.Items = append([]gapBatchItem(nil), j.Items...)
	return cp
}

func gapBatchUpdate(id string, fn func(*gapBatchJob)) {
	gapBatchMu.Lock()
	defer gapBatchMu.Unlock()
	if j := gapBatchJobs[id]; j != nil {
		fn(j)
	}
}

func gapBatchPruneLocked() {
	const keep = 20
	for len(gapBatchOrder) > keep {
		old := gapBatchOrder[0]
		if j := gapBatchJobs[old]; j != nil && j.Status == "running" {
			return
		}
		delete(gapBatchJobs, old)
		gapBatchOrder = gapBatchOrder[1:]
	}
}

func gapBatchStatusOf(it map[string]any) (int, bool) {
	if it["mdc_status"] == nil {
		return 0, false
	}
	return int(intval(it["mdc_status"])), true
}

func gapStartBatch(lib, filter, q string, limit int, dryRun bool) (gapBatchJob, int, string) {
	if !features.Mdc || DBFile == "" {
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

	gapBatchMu.Lock()
	for _, id := range gapBatchOrder {
		if j := gapBatchJobs[id]; j != nil && j.Status == "running" &&
			j.Lib == lib && j.Filter == filter && j.Q == q {
			gapBatchMu.Unlock()
			return gapBatchJob{}, 409, "已有相同条件的批量任务进行中"
		}
	}
	gapBatchMu.Unlock()

	d := gapItems(lib, filter, q, 1, limit)
	raw, _ := d["items"].([]map[string]any)
	items := make([]gapBatchItem, 0, len(raw))
	for _, it := range raw {
		gi := gapBatchItem{ID: str(it["id"]), Name: str(it["name"]), Num: str(it["num"])}
		if mid := intval(it["mdc_id"]); mid > 0 {
			gi.MDCId = mid
		}
		st, hasSt := gapBatchStatusOf(it)
		hp := str(it["path"])
		switch {
		case str(it["mdc_state"]) != "linked" || gi.MDCId == 0:
			gi.Action, gi.Reason = "skipped", "未关联 MDC 任务"
		case hasSt && (st == 0 || st == 1 || st == 3 || st == 4):
			gi.Action, gi.Reason = "skipped", "MDC 任务处理中"
		case hp == "" || !fileExists(hp):
			gi.Action, gi.Reason = "skipped", "源文件不存在"
		case dryRun:
			gi.Action = "planned"
		default:
			gi.Action = "queued"
		}
		items = append(items, gi)
	}

	now := time.Now().Unix()
	gapBatchMu.Lock()
	gapBatchSeq++
	id := fmt.Sprintf("gb%d-%d", now, gapBatchSeq)
	j := &gapBatchJob{
		ID: id, Lib: lib, Filter: filter, Q: q, Limit: limit,
		Matched: int(intval(d["total"])), DryRun: dryRun,
		Status: "running", Total: len(items), StartedAt: now, Items: items,
	}
	queued := 0
	for _, it := range j.Items {
		switch it.Action {
		case "skipped":
			j.Skipped++
			j.Done++
		case "queued":
			queued++
		case "planned":
			j.Done++
		}
	}
	if queued == 0 || dryRun {
		j.Status = "done"
		j.FinishedAt = now
	}
	gapBatchJobs[id] = j
	gapBatchOrder = append(gapBatchOrder, id)
	gapBatchPruneLocked()
	shouldRun := j.Status == "running"
	snap := gapBatchSnapshotLocked(j)
	gapBatchMu.Unlock()

	if shouldRun {
		go gapBatchRun(id)
	}
	return snap, 200, ""
}

func gapBatchRun(id string) {
	gapBatchMu.Lock()
	j := gapBatchJobs[id]
	queue := []int{}
	if j != nil {
		for i := range j.Items {
			if j.Items[i].Action == "queued" {
				queue = append(queue, i)
			}
		}
	}
	gapBatchMu.Unlock()
	if len(queue) == 0 {
		gapBatchUpdate(id, func(j *gapBatchJob) {
			j.Status = "done"
			j.FinishedAt = time.Now().Unix()
		})
		return
	}

	ch := make(chan int)
	workers := 2
	if len(queue) < workers {
		workers = len(queue)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range ch {
				gapBatchProcess(id, idx)
			}
		}()
	}
	for _, idx := range queue {
		ch <- idx
	}
	close(ch)
	wg.Wait()

	gapCacheClear()
	mdcLookupCacheClear()
	catalogItemsCacheClear()
	gapBatchUpdate(id, func(j *gapBatchJob) {
		j.Status = "done"
		j.Running = 0
		j.FinishedAt = time.Now().Unix()
	})
}

func gapBatchProcess(jobID string, idx int) {
	gapBatchMu.Lock()
	j := gapBatchJobs[jobID]
	if j == nil || idx < 0 || idx >= len(j.Items) {
		gapBatchMu.Unlock()
		return
	}
	it := j.Items[idx]
	it.Action = "waiting"
	it.StartedAt = time.Now().Unix()
	j.Items[idx] = it
	j.Running++
	gapBatchMu.Unlock()

	finish := func(action, reason string, st int) {
		gapBatchUpdate(jobID, func(j *gapBatchJob) {
			if idx < len(j.Items) {
				x := &j.Items[idx]
				x.Action = action
				x.Reason = reason
				x.TaskStatus = st
				x.FinishedAt = time.Now().Unix()
			}
			if j.Running > 0 {
				j.Running--
			}
			j.Done++
			switch action {
			case "rescanned":
				j.Rescanned++
			case "failed":
				j.Failed++
			case "skipped":
				j.Skipped++
			}
		})
	}

	code, _, errMsg, tid := mdcRestartCatalogItem(it.ID)
	if errMsg != "" || code >= 400 {
		if errMsg == "" {
			errMsg = fmt.Sprintf("MDC 返回 %d", code)
		}
		finish("failed", errMsg, 0)
		return
	}
	gapBatchUpdate(jobID, func(j *gapBatchJob) {
		if idx < len(j.Items) {
			j.Items[idx].MDCId = tid
		}
		j.Submitted++
	})

	st, errText, ok := gapBatchWaitTask(tid)
	if !ok {
		finish("failed", "等待 MDC 任务超时", 0)
		return
	}
	if st != 2 {
		msg := fmt.Sprintf("MDC 任务失败（状态 %d）", st)
		if errText != "" {
			msg += "：" + errText
		}
		finish("failed", msg, st)
		return
	}
	if !catalogRescanItem(it.ID) {
		finish("failed", "MDC 完成但重扫条目失败", st)
		return
	}
	finish("rescanned", "", st)
}

func gapBatchWaitTask(tid int64) (int, string, bool) {
	deadline := time.Now().Add(10 * time.Minute)
	for {
		if rows, err := queryMaps(DBFile, "select status,error_message from task where id=?", tid); err == nil && len(rows) > 0 {
			st := int(intval(rows[0]["status"]))
			em := str(rows[0]["error_message"])
			if st == 2 || st < 0 || st == 5 {
				return st, em, true
			}
		}
		if time.Now().After(deadline) {
			return 0, "", false
		}
		time.Sleep(1500 * time.Millisecond)
	}
}

func handleGapBatchRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		sendErr(w, 405, "method not allowed")
		return
	}
	if catalogDB == nil {
		sendErr(w, 503, "catalog not ready")
		return
	}
	var req struct {
		Lib    string `json:"lib"`
		Filter string `json:"filter"`
		Q      string `json:"q"`
		Limit  int    `json:"limit"`
		DryRun bool   `json:"dry_run"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		sendErr(w, 400, "bad request")
		return
	}
	snap, code, msg := gapStartBatch(strings.TrimSpace(req.Lib), strings.TrimSpace(req.Filter), strings.TrimSpace(req.Q), req.Limit, req.DryRun)
	if code != 200 {
		sendErr(w, code, msg)
		return
	}
	log.Printf("[gaps] batch job %s filter=%s total=%d queued=%d skipped=%d dry_run=%v", snap.ID, snap.Filter, snap.Total, snap.Total-snap.Skipped, snap.Skipped, snap.DryRun)
	sendJSON(w, 200, snap)
}

func handleGapBatchStatus(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(queryParam(r, "id", ""))
	gapBatchMu.Lock()
	var snap *gapBatchJob
	if id != "" {
		if j := gapBatchJobs[id]; j != nil {
			x := gapBatchSnapshotLocked(j)
			snap = &x
		}
	} else if len(gapBatchOrder) > 0 {
		if j := gapBatchJobs[gapBatchOrder[len(gapBatchOrder)-1]]; j != nil {
			x := gapBatchSnapshotLocked(j)
			snap = &x
		}
	}
	gapBatchMu.Unlock()
	if snap == nil {
		sendErr(w, 404, "job not found")
		return
	}
	sendJSON(w, 200, snap)
}

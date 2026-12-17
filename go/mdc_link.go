package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	mdcTargetPrefix = "/av/115open/R+18/待整理/刮削中/刮削目录/"
	mdcJavMarker    = "/R+18/JAV/"
	mdcJavMount     = "/av1/R+18/JAV/"
)

type mdcTaskRow struct {
	ID       int64
	Status   int
	Stage    int
	Target   string
	Number   string
	NormNum  string
	ErrorMsg string
}

type mdcLookupEntry struct {
	at   time.Time
	task *mdcTaskRow
}

var mdcLookupCache = struct {
	sync.Mutex
	m map[string]mdcLookupEntry
}{m: map[string]mdcLookupEntry{}}

var mdcRestartState = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

var mdcAddState = struct {
	sync.Mutex
	m map[string]time.Time
}{m: map[string]time.Time{}}

func mdcLookupCacheClear() {
	mdcLookupCache.Lock()
	mdcLookupCache.m = map[string]mdcLookupEntry{}
	mdcLookupCache.Unlock()
}

func mdcRelFromFolder(folder string) (string, bool) {
	f := filepath.ToSlash(folder)
	mark := mdcJavMarker
	i := strings.Index(f, mark)
	if i < 0 {
		mark = strings.TrimPrefix(mdcJavMarker, "/")
		i = strings.Index(f, mark)
	}
	if i < 0 {
		return "", false
	}
	rel := strings.TrimPrefix(f[i+len(mark):], "/")
	rel = strings.TrimSuffix(rel, "/")
	if rel == "" {
		return "", false
	}
	return rel, true
}

func normalizeMdcNumber(s string) string {
	return strings.ToUpper(strings.TrimSpace(s))
}

func mdcRowsFromMaps(rows []map[string]any) []mdcTaskRow {
	out := make([]mdcTaskRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, mdcTaskRow{
			ID: intval(r["id"]), Status: int(intval(r["status"])), Stage: int(intval(r["stage"])),
			Target: str(r["target_path"]), Number: str(r["number"]),
			NormNum: str(r["normalized_number"]), ErrorMsg: str(r["error_message"]),
		})
	}
	return out
}

func mdcPickRow(rows []mdcTaskRow, base string) *mdcTaskRow {
	if len(rows) == 0 {
		return nil
	}
	// 正在处理的任务优先（重刮时 target_path 可能还是空，靠番号兜底也能抓到）
	var active *mdcTaskRow
	for i := range rows {
		st := rows[i].Status
		if st == 0 || st == 1 || st == 3 || st == 4 {
			if active == nil || rows[i].ID > active.ID {
				active = &rows[i]
			}
		}
	}
	if active != nil {
		return active
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem != "" {
		var exact *mdcTaskRow
		for i := range rows {
			tb := filepath.Base(rows[i].Target)
			if tb == "" {
				continue
			}
			if strings.TrimSuffix(tb, filepath.Ext(tb)) == stem {
				if exact == nil || rows[i].ID > exact.ID {
					exact = &rows[i]
				}
			}
		}
		if exact != nil {
			return exact
		}
	}
	best := &rows[0]
	for i := range rows {
		if rows[i].ID > best.ID {
			best = &rows[i]
		}
	}
	return best
}

func mdcLookupTask(rel, num, base string) *mdcTaskRow {
	cands := []mdcTaskRow{}
	rel = strings.Trim(strings.TrimSpace(rel), "/")
	if rel != "" {
		// 普通刮削的 target 在刮削目录；原地刮削（link_mode=3）的 target/source 在 /av1/R+18/JAV。
		for _, base := range []string{mdcTargetPrefix, mdcJavMount} {
			lo := base + rel + "/"
			hi := base + rel + "0"
			rows, err := queryMaps(DBFile,
				"select id,status,stage,target_path,number,normalized_number,error_message from task where target_path >= ? and target_path < ? limit 30",
				lo, hi)
			if err == nil {
				cands = append(cands, mdcRowsFromMaps(rows)...)
			}
		}
	}
	nn := normalizeMdcNumber(num)
	if nn != "" {
		rows, err := queryMaps(DBFile,
			"select id,status,stage,target_path,number,normalized_number,error_message from task where normalized_number=? order by id desc limit 20",
			nn)
		if err == nil {
			// 目录精确命中时只补充更新/处理中的同番号任务，避免串到别的目录
			for _, r := range mdcRowsFromMaps(rows) {
				if len(cands) == 0 || r.Status == 0 || r.Status == 1 || r.Status == 3 || r.Status == 4 || r.ID > cands[0].ID {
					cands = append(cands, r)
				}
			}
		}
	}
	return mdcPickRow(cands, base)
}

func mdcTaskForItem(folder, num, base string) *mdcTaskRow {
	if !features.Mdc || DBFile == "" {
		return nil
	}
	rel, ok := mdcRelFromFolder(folder)
	if !ok {
		return nil
	}
	key := rel + "|" + normalizeMdcNumber(num) + "|" + base
	mdcLookupCache.Lock()
	if e, ok := mdcLookupCache.m[key]; ok && time.Since(e.at) < 2*time.Minute {
		t := e.task
		mdcLookupCache.Unlock()
		return t
	}
	mdcLookupCache.Unlock()
	t := mdcLookupTask(rel, num, base)
	mdcLookupCache.Lock()
	if len(mdcLookupCache.m) > 2000 {
		mdcLookupCache.m = map[string]mdcLookupEntry{}
	}
	mdcLookupCache.m[key] = mdcLookupEntry{at: time.Now(), task: t}
	mdcLookupCache.Unlock()
	return t
}

func catalogMdcFields(folder, num, base string) map[string]any {
	out := map[string]any{
		"mdc_lib": false, "mdc_state": "non_mdc", "mdc_id": nil,
		"mdc_number": "", "mdc_status": nil, "mdc_stage": nil, "mdc_error": "",
	}
	if !features.Mdc || DBFile == "" {
		return out
	}
	if _, ok := mdcRelFromFolder(folder); !ok {
		return out
	}
	out["mdc_lib"] = true
	t := mdcTaskForItem(folder, num, base)
	if t == nil {
		out["mdc_state"] = "unlinked"
		return out
	}
	out["mdc_state"] = "linked"
	out["mdc_id"] = t.ID
	out["mdc_number"] = t.Number
	out["mdc_status"] = t.Status
	out["mdc_stage"] = t.Stage
	out["mdc_error"] = t.ErrorMsg
	return out
}

func mdcRestartAllow(pub string) bool {
	now := time.Now()
	mdcRestartState.Lock()
	defer mdcRestartState.Unlock()
	if len(mdcRestartState.m) > 500 {
		for k, t := range mdcRestartState.m {
			if now.Sub(t) > time.Minute {
				delete(mdcRestartState.m, k)
			}
		}
	}
	if t, ok := mdcRestartState.m[pub]; ok && now.Sub(t) < 5*time.Second {
		return false
	}
	mdcRestartState.m[pub] = now
	return true
}

// mdcRestartCatalogItem 按 public_id 找到 catalog 条目目录，再找 MDC task 并重启。
func mdcRestartCatalogItem(pub string) (int, string, string, int64) {
	it := catalogItemByPublic(pub)
	if it == nil {
		return 404, "", "item not found", 0
	}
	rows := catalogQueryMaps(`select mf.host_path from item i join media_file mf on mf.item_id=i.id
		where i.public_id=? order by mf.is_primary desc, mf.id limit 1`, pub)
	if len(rows) == 0 {
		return 404, "", "item has no media file", 0
	}
	hp := str(rows[0]["host_path"])
	if hp == "" {
		return 404, "", "item has no media file", 0
	}
	folder := filepath.Dir(hp)
	num := catFirst(str(it["num"]), numOf(str(it["title"])))
	t := mdcTaskForItem(folder, num, filepath.Base(hp))
	if t == nil {
		return 404, "", "没有匹配到 MDC 任务", 0
	}
	if !mdcRestartAllow(pub) {
		return 429, "", "操作太频繁，请 5 秒后再试", t.ID
	}
	code, text := mdcCall("POST", fmt.Sprintf("/api/tasks/%d/restart", t.ID), map[string]any{})
	mdcLookupCacheClear()
	gapCacheClear()
	if len(text) > 500 {
		text = text[:500]
	}
	if code >= 400 {
		return 502, text, fmt.Sprintf("MDC 返回 %d", code), t.ID
	}
	return 200, text, "", t.ID
}

func mdcAddAllow(pub string) bool {
	now := time.Now()
	mdcAddState.Lock()
	defer mdcAddState.Unlock()
	if len(mdcAddState.m) > 500 {
		for k, t := range mdcAddState.m {
			if now.Sub(t) > time.Minute {
				delete(mdcAddState.m, k)
			}
		}
	}
	if t, ok := mdcAddState.m[pub]; ok && now.Sub(t) < 10*time.Second {
		return false
	}
	mdcAddState.m[pub] = now
	return true
}

// mdcAddCatalogItem 将未关联 MDC 的 JAV 条目以“原地整理”方式提交给 MDCNG：
// link_mode=3 不移动源文件，metadata_dir_mode=in_place 把 nfo/海报写回条目目录。
func mdcAddCatalogItem(pub string) (int, string, string, int64) {
	it := catalogItemByPublic(pub)
	if it == nil {
		return 404, "", "item not found", 0
	}
	rows := catalogQueryMaps(`select mf.host_path from item i join media_file mf on mf.item_id=i.id
		where i.public_id=? order by mf.is_primary desc, mf.id`, pub)
	if len(rows) == 0 {
		return 404, "", "item has no media file", 0
	}
	mdcLookupCacheClear()
	srcs := []string{}
	seen := map[string]bool{}
	firstFolder := ""
	firstBase := ""
	for _, r := range rows {
		hp := str(r["host_path"])
		if hp == "" {
			continue
		}
		folder := filepath.Dir(hp)
		rel, ok := mdcRelFromFolder(folder)
		if !ok {
			continue
		}
		if !fileExists(hp) {
			continue
		}
		src := mdcJavMount + rel + "/" + filepath.Base(hp)
		if !seen[src] {
			seen[src] = true
			srcs = append(srcs, src)
		}
		if firstFolder == "" {
			firstFolder = folder
			firstBase = filepath.Base(hp)
		}
	}
	if len(srcs) == 0 {
		return 400, "", "没有可加入刮削的 JAV 文件", 0
	}
	num := catFirst(str(it["num"]), numOf(str(it["title"])))
	if t := mdcTaskForItem(firstFolder, num, firstBase); t != nil {
		return 409, "", "该条目已关联 MDC 任务", t.ID
	}
	if !mdcAddAllow(pub) {
		return 429, "", "操作太频繁，请 10 秒后再试", 0
	}
	payload := map[string]any{
		"pathes":                         srcs,
		"target_folder":                  "",
		"link_mode":                      3,
		"delete_empty_parent_after_move": false,
		"job_mode":                       "scrape",
		"copy_config_from":               nil,
		"metadata_dir_mode":              "in_place",
		"skip_options":                   map[string]any{"skip_existing_nfo": false, "verify_local_metadata_before_skip": false},
	}
	code, text := mdcCall("POST", "/api/manual-jobs", payload)
	if code >= 400 {
		if len(text) > 500 {
			text = text[:500]
		}
		return 502, text, fmt.Sprintf("MDC 返回 %d", code), 0
	}
	mdcLookupCacheClear()
	gapCacheClear()
	jobID := int64(0)
	if c, txt := mdcCall("GET", "/api/manual-jobs?limit=30", nil); c < 400 {
		if m := jsonObj(txt); m != nil {
			if arr, ok := m["data"].([]any); ok {
				for _, x := range arr {
					jm, ok := x.(map[string]any)
					if !ok {
						continue
					}
					if strings.Contains(str(jm["source_pathes"]), srcs[0]) {
						if id := intval(jm["id"]); id > jobID {
							jobID = id
						}
					}
				}
			}
		}
	}
	return 200, text, "", jobID
}

// catalogRescanItem 仅重扫当前条目所在目录（MDC 完成后用）。
func catalogRescanItem(pub string) bool {
	if catalogDB == nil || pub == "" {
		return false
	}
	rows := catalogQueryMaps(`select i.library_id, i.rel_dir, l.name, l.source, l.root_path, l.host_root,
		(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
		from item i join library l on l.id=i.library_id where i.public_id=? and i.deleted_at=0 limit 1`, pub)
	if len(rows) == 0 {
		return false
	}
	r := rows[0]
	hostRoot := str(r["host_root"])
	if hostRoot == "" {
		hostRoot = str(r["root_path"])
	}
	folder := ""
	if hostRoot != "" && str(r["rel_dir"]) != "" {
		folder = filepath.Join(hostRoot, itemFolderRel(str(r["rel_dir"])))
	}
	if folder == "" {
		if hp := str(r["host_path"]); hp != "" {
			folder = filepath.Dir(hp)
		}
	}
	lib := catalogLibByHostFolder(folder)
	if lib == nil {
		lib = &Library{Name: str(r["name"]), Source: str(r["source"]), Path: hostRoot}
	}
	_, err := catalogIndexFolder(*lib, folder, true, true)
	catalogUpdateLibStat(intval(r["library_id"]))
	catalogItemsCacheClear()
	mdcLookupCacheClear()
	gapCacheClear()
	return err == nil
}

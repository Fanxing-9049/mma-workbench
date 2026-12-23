package server

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Western integration (phase 1): read-only view over western-watch's state
// file. It never writes the state file and never starts a western-watch run.

type westernRecord struct {
	Status     string  `json:"status"`
	Error      string  `json:"error"`
	Time       float64 `json:"time"`
	Base       string  `json:"base"`
	Studio     string  `json:"studio"`
	Title      string  `json:"title"`
	SceneID    string  `json:"scene_id"`
	MergedInto string  `json:"merged_into"`
}

type westernStateFile struct {
	Processed map[string]westernRecord `json:"processed"`
}

type westernInfo struct {
	Status     string
	Error      string
	Time       float64
	Studio     string
	Base       string
	Title      string
	SceneID    string
	MergedInto string
}

type westernStatusSnapshot struct {
	UpdatedAt   int64              `json:"updated_at"`
	SourceCID   string             `json:"source_cid"`
	SourceItems int                `json:"source_items"`
	Pending     []westernQueueItem `json:"pending"`
	Retry       []westernQueueItem `json:"retry"`
	Counts      westernStatusCount `json:"counts"`
	Error       string             `json:"error,omitempty"`
}

type westernStatusCount struct {
	Pending int `json:"pending"`
	Retry   int `json:"retry"`
	Ready   int `json:"ready"`
}

type westernQueueItem struct {
	Key         string  `json:"key"`
	CID         string  `json:"cid,omitempty"`
	FID         string  `json:"fid,omitempty"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	Size        int64   `json:"size,omitempty"`
	Status      string  `json:"status"`
	Error       string  `json:"error,omitempty"`
	Base        string  `json:"base,omitempty"`
	Studio      string  `json:"studio,omitempty"`
	Time        float64 `json:"time,omitempty"`
	NextRetryAt int64   `json:"next_retry_at,omitempty"`
	Ready       bool    `json:"ready"`
}

type westernIndex struct {
	ByKey  map[string]westernInfo
	ByBase map[string]westernInfo
	Error  string
}

type westernCache struct {
	mu        sync.Mutex
	idx       *westernIndex
	idxAt     time.Time
	idxStamp  string
	libs      map[string]bool
	libsAt    time.Time
	fileStamp string
}

const westernCacheTTL = 30 * time.Second

func (s *Server) westernEnabled() bool {
	return s.cfgSnap().WesternEnabled && strings.TrimSpace(s.cfgSnap().WesternStateFile) != ""
}

func (s *Server) westernInvalidate() {
	s.westernC.mu.Lock()
	s.westernC.idx = nil
	s.westernC.libs = nil
	s.westernC.mu.Unlock()
}

func (s *Server) loadWesternIndex() *westernIndex {
	idx := &westernIndex{ByKey: map[string]westernInfo{}, ByBase: map[string]westernInfo{}}
	if !s.westernEnabled() {
		return idx
	}
	b, err := os.ReadFile(s.cfgSnap().WesternStateFile)
	if err != nil {
		idx.Error = err.Error()
		return idx
	}
	var sf westernStateFile
	if err := json.Unmarshal(b, &sf); err != nil {
		idx.Error = err.Error()
		log.Printf("[western] parse state: %v", err)
		return idx
	}
	baseCount := map[string]int{}
	baseMap := map[string]westernInfo{}
	for _, rec := range sf.Processed {
		studio := strings.TrimSpace(rec.Studio)
		base := strings.TrimSpace(rec.Base)
		if studio == "" || base == "" {
			continue
		}
		key := strings.ToLower(studio + "/" + base)
		info := westernInfo{
			Status:     strings.ToLower(strings.TrimSpace(rec.Status)),
			Error:      rec.Error,
			Time:       rec.Time,
			Studio:     studio,
			Base:       base,
			Title:      rec.Title,
			SceneID:    rec.SceneID,
			MergedInto: rec.MergedInto,
		}
		if cur, ok := idx.ByKey[key]; ok && info.Time < cur.Time {
			continue
		}
		idx.ByKey[key] = info
		bk := strings.ToLower(base)
		baseCount[bk]++
		baseMap[bk] = info
	}
	for bk, info := range baseMap {
		if baseCount[bk] == 1 {
			idx.ByBase[bk] = info
		}
	}
	return idx
}

func westernFileStamp(path string) string {
	if strings.TrimSpace(path) == "" {
		return "unset"
	}
	st, err := os.Stat(path)
	if err != nil {
		return path + "|missing"
	}
	return fmt.Sprintf("%s|%d|%d", path, st.ModTime().UnixNano(), st.Size())
}

func (s *Server) westernIndexCached() *westernIndex {
	stamp := westernFileStamp(s.cfgSnap().WesternStateFile)
	s.westernC.mu.Lock()
	if s.westernC.idx != nil && s.westernC.idxStamp == stamp && time.Since(s.westernC.idxAt) < westernCacheTTL {
		idx := s.westernC.idx
		s.westernC.mu.Unlock()
		return idx
	}
	s.westernC.mu.Unlock()
	idx := s.loadWesternIndex()
	s.westernC.mu.Lock()
	s.westernC.idx = idx
	s.westernC.idxAt = time.Now()
	s.westernC.idxStamp = stamp
	s.westernC.mu.Unlock()
	return idx
}

// westernGapStateStamp fingerprints only the processed-state file. The live
// queue snapshot (western_status.json) is read on demand by /queues and must
// not invalidate the gap snapshot while western-watch is running.
func (s *Server) westernGapStateStamp() string {
	return westernFileStamp(s.cfgSnap().WesternStateFile)
}

func (s *Server) westernRefreshGapCaches() {
	if !s.westernEnabled() {
		return
	}
	stamp := s.westernGapStateStamp()
	s.westernC.mu.Lock()
	prev := s.westernC.fileStamp
	if prev == "" {
		s.westernC.fileStamp = stamp
		s.westernC.mu.Unlock()
		return
	}
	if prev == stamp {
		s.westernC.mu.Unlock()
		return
	}
	s.westernC.fileStamp = stamp
	s.westernC.mu.Unlock()
	s.gapCacheClearDeferred()
}

func (idx *westernIndex) match(lib, rel string) (westernInfo, bool) {
	if idx == nil || len(idx.ByKey) == 0 {
		return westernInfo{}, false
	}
	lib = strings.TrimSpace(lib)
	rel = strings.TrimSpace(itemFolderRel(rel))
	if lib == "" || rel == "" {
		return westernInfo{}, false
	}
	base := filepath.Base(rel)
	candidates := []string{
		lib + "/" + rel,
		rel,
		lib + "/" + base,
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		k := strings.ToLower(strings.TrimSpace(c))
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if info, ok := idx.ByKey[k]; ok {
			return info, true
		}
	}
	if info, ok := idx.ByBase[strings.ToLower(base)]; ok {
		return info, true
	}
	return westernInfo{}, false
}

func (s *Server) westernRootMatches(p string) bool {
	root := strings.TrimSpace(s.cfgSnap().WesternMetadataRoot)
	if root == "" || strings.TrimSpace(p) == "" {
		return false
	}
	root = filepath.Clean(root)
	for _, cand := range []string{p, s.resolveHostPath(p)} {
		cand = filepath.Clean(cand)
		if cand == root || strings.HasPrefix(cand, root+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (s *Server) westernLibrarySet() map[string]bool {
	if !s.westernEnabled() {
		return map[string]bool{}
	}
	s.westernC.mu.Lock()
	if s.westernC.libs != nil && time.Since(s.westernC.libsAt) < westernCacheTTL {
		libs := s.westernC.libs
		s.westernC.mu.Unlock()
		return libs
	}
	s.westernC.mu.Unlock()

	names := map[string]bool{}
	for _, n := range s.cfgSnap().WesternLibraries {
		if n = strings.TrimSpace(n); n != "" {
			names[n] = true
		}
	}
	c := s.catUsable()
	if c == nil {
		if cc := s.cat; cc != nil && cc.enabled && cc.db != nil {
			c = cc
		}
	}
	if c != nil && c.db != nil {
		rows, err := queryMaps(c.db, "select name, coalesce(root_path,'') as root_path, coalesce(host_root,'') as host_root from library where enabled=1")
		if err == nil {
			for _, r := range rows {
				name := mapStr(r, "name")
				if name == "" || names[name] {
					continue
				}
				if s.westernRootMatches(mapStr(r, "root_path")) || s.westernRootMatches(mapStr(r, "host_root")) {
					names[name] = true
				}
			}
		} else {
			log.Printf("[western] library query: %v", err)
		}
	}
	if len(names) == 0 && c != nil && !c.isUsable() {
		// Catalog is still bootstrapping; do not cache an empty auto-detected set.
		return names
	}
	s.westernC.mu.Lock()
	s.westernC.libs = names
	s.westernC.libsAt = time.Now()
	s.westernC.mu.Unlock()
	return names
}

func (s *Server) westernLibNames() []string {
	libs := s.westernLibrarySet()
	names := make([]string, 0, len(libs))
	for name := range libs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sqlInPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func (s *Server) westernLibrary(lib string) bool {
	if strings.TrimSpace(lib) == "" {
		return false
	}
	return s.westernLibrarySet()[lib]
}

func (s *Server) westernHostPath(p string) bool {
	if !s.westernEnabled() {
		return false
	}
	return s.westernRootMatches(p)
}

func (s *Server) westernItemState(it map[string]any) (eligible bool, info westernInfo, matched bool) {
	lib := mapStr(it, "lib")
	if !s.westernLibrary(lib) {
		return false, westernInfo{}, false
	}
	idx := s.westernIndexCached()
	info, matched = idx.match(lib, mapStr(it, "rel_dir"))
	return true, info, matched
}

func applyWesternState(out map[string]any, eligible bool, info westernInfo, matched bool) {
	out["western_lib"] = eligible
	if !eligible {
		out["western_state"] = ""
		out["western_matched"] = false
		return
	}
	state := info.Status
	if !matched || state == "" {
		state = "unscraped"
	}
	out["western_state"] = state
	out["western_matched"] = matched
	out["western_error"] = info.Error
	out["western_time"] = info.Time
	out["western_title"] = info.Title
	out["western_merged_into"] = info.MergedInto
}

func (s *Server) westernStatusPath() string {
	if strings.TrimSpace(s.cfgSnap().WesternStatusFile) != "" {
		return s.cfgSnap().WesternStatusFile
	}
	if strings.TrimSpace(s.cfgSnap().WesternStateFile) != "" {
		return filepath.Join(filepath.Dir(s.cfgSnap().WesternStateFile), "western_status.json")
	}
	return ""
}

func (s *Server) westernRetrySeconds() int {
	if s.cfgSnap().WesternRetryFailedS > 0 {
		return s.cfgSnap().WesternRetryFailedS
	}
	return 3600
}

// westernRetryFromState computes the retry queue from the state file alone.
// It is the read-only fallback when western-watch has not written its status
// snapshot yet; it never modifies the state file.
func (s *Server) westernRetryFromState() (retry []westernQueueItem, statusErr string) {
	retry = []westernQueueItem{}
	if !s.westernEnabled() {
		return retry, ""
	}
	b, err := os.ReadFile(s.cfgSnap().WesternStateFile)
	if err != nil {
		return retry, err.Error()
	}
	var sf westernStateFile
	if err := json.Unmarshal(b, &sf); err != nil {
		return retry, err.Error()
	}
	now := time.Now().Unix()
	for key, rec := range sf.Processed {
		st := strings.ToLower(strings.TrimSpace(rec.Status))
		switch st {
		case "failed", "rate_limited", "processing", "running", "pending", "queued":
		default:
			continue
		}
		next := int64(0)
		if rec.Time > 0 {
			next = int64(rec.Time) + int64(s.westernRetrySeconds())
		}
		retry = append(retry, westernQueueItem{
			Key: key, Name: rec.Base, Kind: "state", Status: st, Error: rec.Error,
			Base: rec.Base, Studio: rec.Studio, Time: rec.Time,
			NextRetryAt: next, Ready: next == 0 || now >= next,
		})
	}
	sort.Slice(retry, func(i, j int) bool {
		if retry[i].Name == retry[j].Name {
			return retry[i].Key < retry[j].Key
		}
		return retry[i].Name < retry[j].Name
	})
	return retry, ""
}

func (s *Server) westernQueues() map[string]any {
	out := map[string]any{
		"enabled":           s.westernEnabled(),
		"status_file":       s.westernStatusPath(),
		"retry_failed_s":    s.westernRetrySeconds(),
		"pending":           []westernQueueItem{},
		"retry":             []westernQueueItem{},
		"counts":            westernStatusCount{},
		"pending_available": false,
	}
	if !s.westernEnabled() {
		return out
	}
	path := s.westernStatusPath()
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			var snap westernStatusSnapshot
			if err := json.Unmarshal(b, &snap); err == nil {
				if snap.Pending == nil {
					snap.Pending = []westernQueueItem{}
				}
				if snap.Retry == nil {
					snap.Retry = []westernQueueItem{}
				}
				counts := snap.Counts
				counts.Pending = len(snap.Pending)
				counts.Retry = len(snap.Retry)
				if counts.Ready == 0 && len(snap.Retry) > 0 {
					for _, it := range snap.Retry {
						if it.Ready {
							counts.Ready++
						}
					}
				}
				out["status_updated_at"] = snap.UpdatedAt
				out["source_cid"] = snap.SourceCID
				out["source_items"] = snap.SourceItems
				out["pending"] = snap.Pending
				out["retry"] = snap.Retry
				out["counts"] = counts
				out["pending_available"] = true
				if snap.Error != "" {
					out["status_error"] = snap.Error
				}
				return out
			} else {
				out["status_error"] = "status snapshot parse failed: " + err.Error()
			}
		} else {
			out["status_error"] = "status snapshot not found: " + err.Error()
		}
	}
	retry, stateErr := s.westernRetryFromState()
	counts := westernStatusCount{Retry: len(retry)}
	for _, it := range retry {
		if it.Ready {
			counts.Ready++
		}
	}
	out["retry"] = retry
	out["counts"] = counts
	if stateErr != "" {
		out["state_error"] = stateErr
	}
	return out
}

func (s *Server) handleWesternQueues(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.westernQueues())
}

// gapSyncWesternTables rebuilds the catalog-side western_lib/western_item
// lookup tables from the current state snapshot. It is invoked by the gap
// workbench during snapshot builds and never writes the western state file.
func (s *Server) gapSyncWesternTables() {
	if s.gaps == nil {
		return
	}
	libs := s.westernLibrarySet()
	widx := s.loadWesternIndex()
	names := s.westernLibNames()
	s.gaps.WithTables(func(db *sql.DB) {
		if db == nil {
			return
		}
		rows := []map[string]any{}
		var err error
		if len(names) > 0 {
			args := make([]any, 0, len(names))
			for _, name := range names {
				args = append(args, name)
			}
			rows, err = queryMaps(db, `select i.id, coalesce(i.rel_dir,'') as rel_dir, l.name as lib
				from item i join library l on l.id=i.library_id
				where i.deleted_at=0 and l.enabled=1 and l.name in (`+sqlInPlaceholders(len(names))+`)`, args...)
		}
		if err != nil {
			log.Printf("[gaps] western items query: %v", err)
			return
		}
		tx, err := db.Begin()
		if err != nil {
			log.Printf("[gaps] western begin: %v", err)
			return
		}
		defer tx.Rollback()
		_, _ = tx.Exec("delete from western_lib")
		_, _ = tx.Exec("delete from western_item")
		for name := range libs {
			_, _ = tx.Exec("insert or ignore into western_lib(name) values(?)", name)
		}
		ins, err := tx.Prepare(`insert or replace into western_item(item_id,lib,rel,state,error,state_time,studio,base,matched) values(?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return
		}
		for _, r := range rows {
			lib := mapStr(r, "lib")
			if !libs[lib] {
				continue
			}
			rel := itemFolderRel(mapStr(r, "rel_dir"))
			info, matched := widx.match(lib, rel)
			state := info.Status
			if !matched || state == "" {
				state = "unscraped"
			}
			matchedInt := 0
			if matched {
				matchedInt = 1
			}
			_, _ = ins.Exec(mapInt64Must(r, "id"), lib, rel, state, info.Error, info.Time, info.Studio, info.Base, matchedInt)
		}
		ins.Close()
		if err := tx.Commit(); err != nil {
			log.Printf("[gaps] western commit: %v", err)
		}
	})
}

// westernGapStats computes the western counters for the gap workbench. It is
// merged into the catalog stats map by the gaps service.
func (s *Server) westernGapStats(db *sql.DB) map[string]any {
	out := map[string]any{
		"western_enabled":      s.westernEnabled(),
		"western_total":        int64(0),
		"western_no_poster":    int64(0),
		"western_no_overview":  int64(0),
		"western_missing_any":  int64(0),
		"western_done":         int64(0),
		"western_failed":       int64(0),
		"western_rate_limited": int64(0),
		"western_problem":      int64(0),
		"western_processing":   int64(0),
		"western_unknown":      int64(0),
		"western_merged":       int64(0),
	}
	if db == nil || !s.westernEnabled() {
		return out
	}
	widx := s.loadWesternIndex()
	var wTotal, wNoPoster, wNoOverview, wMissingAny, wDone, wFailed, wRateLimited, wProcessing, wUnknown, wMerged int64
	names := s.westernLibNames()
	var rows *sql.Rows
	var err error
	if len(names) > 0 {
		args := make([]any, 0, len(names))
		for _, name := range names {
			args = append(args, name)
		}
		rows, err = db.Query(`select coalesce(i.rel_dir,''), l.name, coalesce(i.has_poster,0), coalesce(i.has_overview,0)
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1 and l.name in (`+sqlInPlaceholders(len(names))+`)`, args...)
	}
	if err == nil && rows != nil {
		for rows.Next() {
			var rel, lib string
			var hp, ho int64
			if rows.Scan(&rel, &lib, &hp, &ho) != nil {
				continue
			}
			wTotal++
			if hp == 0 {
				wNoPoster++
			}
			if ho == 0 {
				wNoOverview++
			}
			if hp == 0 || ho == 0 {
				wMissingAny++
			}
			info, matched := widx.match(lib, itemFolderRel(rel))
			if !matched || info.Status == "" {
				wUnknown++
				continue
			}
			switch info.Status {
			case "done":
				wDone++
			case "failed":
				wFailed++
			case "rate_limited":
				wRateLimited++
			case "processing", "running", "pending", "queued":
				wProcessing++
			default:
				wUnknown++
			}
			if info.MergedInto != "" {
				wMerged++
			}
		}
		rows.Close()
	}
	out["western_total"] = wTotal
	out["western_no_poster"] = wNoPoster
	out["western_no_overview"] = wNoOverview
	out["western_missing_any"] = wMissingAny
	out["western_done"] = wDone
	out["western_failed"] = wFailed
	out["western_rate_limited"] = wRateLimited
	out["western_problem"] = wFailed + wRateLimited
	out["western_processing"] = wProcessing
	out["western_unknown"] = wUnknown
	out["western_merged"] = wMerged
	return out
}

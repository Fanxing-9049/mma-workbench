package server

import (
	"log"
	"strings"
	"time"
)

type mdcItemInfo struct {
	id     int64
	status int
	stage  int
	number string
	errMsg string
}

type mdcItemIndex struct {
	rel map[string]mdcItemInfo
	num map[string]mdcItemInfo
}

// mdcEligibleLibrary returns true only for the three library families that
// participate in MDC: JAV (R+18/JAV), 洋马 (大洋马) and 黄果短剧.
func mdcEligibleLibrary(name, rootPath string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	p := strings.ToLower(strings.ReplaceAll(rootPath, "\\", "/"))
	if strings.Contains(p, "/r+18/jav") || strings.Contains(p, "/jav/") || strings.HasPrefix(p, "/jav") {
		return true
	}
	if strings.Contains(p, "大洋马") || strings.Contains(n, "洋马") {
		return true
	}
	if strings.Contains(p, "黄果") || strings.Contains(n, "黄果") {
		return true
	}
	return false
}

func (c *Catalog) mdcLibEligible(lib string) bool {
	if c == nil || c.db == nil || strings.TrimSpace(lib) == "" {
		return false
	}
	c.mdcLibMu.RLock()
	if v, ok := c.mdcLibCache[lib]; ok {
		c.mdcLibMu.RUnlock()
		return v
	}
	c.mdcLibMu.RUnlock()
	var root, host string
	_ = c.db.QueryRow("select coalesce(root_path,''), coalesce(host_root,'') from library where name=? limit 1", lib).Scan(&root, &host)
	ok := mdcEligibleLibrary(lib, root) || mdcEligibleLibrary(lib, host)
	c.mdcLibMu.Lock()
	if c.mdcLibCache == nil {
		c.mdcLibCache = map[string]bool{}
	}
	c.mdcLibCache[lib] = ok
	c.mdcLibMu.Unlock()
	return ok
}

func emptyMdcItemIndex() *mdcItemIndex {
	return &mdcItemIndex{rel: map[string]mdcItemInfo{}, num: map[string]mdcItemInfo{}}
}

// buildMdcItemIndex reads mdc_ng.db task index. It does not touch the cache lock.
func (s *Server) buildMdcItemIndex() *mdcItemIndex {
	idx := emptyMdcItemIndex()
	if !s.mdcEnabled() {
		return idx
	}
	db, err := s.mdcDB()
	if err != nil {
		return idx
	}
	rows, err := db.Query("select id, status, stage, coalesce(error_message,''), coalesce(target_path,''), coalesce(number,''), coalesce(normalized_number,'') from task")
	if err != nil {
		return idx
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var status, stage int
		var errMsg, tp, number, nn string
		if rows.Scan(&id, &status, &stage, &errMsg, &tp, &number, &nn) != nil {
			continue
		}
		info := mdcItemInfo{id: id, status: status, stage: stage, number: strings.TrimSpace(number), errMsg: errMsg}
		if info.number == "" {
			info.number = strings.TrimSpace(nn)
		}
		if rel := gapRelFromTarget(tp); rel != "" {
			if cur, ok := idx.rel[rel]; !ok || id > cur.id {
				idx.rel[rel] = info
			}
		}
		key := strings.ToUpper(strings.TrimSpace(nn))
		if key == "" {
			key = strings.ToUpper(strings.TrimSpace(number))
		}
		if key != "" {
			if cur, ok := idx.num[key]; !ok || id > cur.id {
				idx.num[key] = info
			}
		}
	}
	return idx
}

const mdcItemIndexTTL = 60 * time.Second

// mdcItemIndexCached returns the current index immediately. Initial build is
// prewarmed in the background at startup; later refreshes are stale-while-
// revalidate so a JAV library page never waits on mdc_ng.db.
func (s *Server) mdcItemIndexCached() *mdcItemIndex {
	s.mdcItemMu.Lock()
	if s.mdcItemV != nil {
		if time.Since(s.mdcItemAt) >= mdcItemIndexTTL && !s.mdcItemBuilding {
			s.mdcItemBuilding = true
			go s.refreshMdcItemIndex()
		}
		v := s.mdcItemV
		s.mdcItemMu.Unlock()
		return v
	}
	if s.mdcItemBuilding {
		s.mdcItemMu.Unlock()
		return emptyMdcItemIndex()
	}
	s.mdcItemBuilding = true
	s.mdcItemMu.Unlock()
	idx := s.buildMdcItemIndex()
	s.mdcItemMu.Lock()
	s.mdcItemV, s.mdcItemAt, s.mdcItemBuilding = idx, time.Now(), false
	s.mdcItemMu.Unlock()
	return idx
}

func (s *Server) refreshMdcItemIndex() {
	idx := s.buildMdcItemIndex()
	s.mdcItemMu.Lock()
	s.mdcItemV, s.mdcItemAt, s.mdcItemBuilding = idx, time.Now(), false
	s.mdcItemMu.Unlock()
}

func (s *Server) prewarmMdcItemIndex() {
	if !s.mdcEnabled() {
		return
	}
	start := time.Now()
	idx := s.mdcItemIndexCached()
	log.Printf("[mdc] item index warmed in %s (%d rel, %d num)", time.Since(start).Round(time.Millisecond), len(idx.rel), len(idx.num))
}

func (s *Server) mdcItemState(it map[string]any) (eligible bool, info mdcItemInfo, linked bool) {
	lib := mapStr(it, "lib")
	c := s.catUsable()
	if c == nil || !c.mdcLibEligible(lib) {
		return false, mdcItemInfo{}, false
	}
	idx := s.mdcItemIndexCached()
	rel := itemFolderRel(mapStr(it, "rel_dir"))
	if rel != "" {
		if hit, ok := idx.rel[lib+"/"+rel]; ok {
			return true, hit, true
		}
	}
	num := strings.ToUpper(strings.TrimSpace(mapStr(it, "num")))
	if num == "" {
		num = strings.ToUpper(strings.TrimSpace(numOf(mapStr(it, "title"))))
	}
	if num != "" {
		if hit, ok := idx.num[num]; ok {
			return true, hit, true
		}
	}
	return true, mdcItemInfo{}, false
}

func applyMdcState(out map[string]any, eligible bool, info mdcItemInfo, linked bool) {
	if !eligible {
		out["mdc_lib"] = false
		out["mdc_state"] = "non_mdc"
		out["mdc_id"] = nil
		out["mdc_number"] = ""
		out["mdc_status"] = nil
		out["mdc_stage"] = nil
		out["mdc_error"] = ""
		return
	}
	out["mdc_lib"] = true
	if !linked {
		out["mdc_state"] = "unlinked"
		out["mdc_id"] = nil
		out["mdc_number"] = ""
		out["mdc_status"] = nil
		out["mdc_stage"] = nil
		out["mdc_error"] = ""
		return
	}
	out["mdc_state"] = "linked"
	out["mdc_id"] = info.id
	out["mdc_number"] = info.number
	out["mdc_status"] = info.status
	out["mdc_stage"] = info.stage
	out["mdc_error"] = info.errMsg
}

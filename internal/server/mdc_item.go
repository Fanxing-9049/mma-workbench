package server

import (
	"log"
	"mma/internal/mdc"
	"strings"
	"time"
)

type mdcItemInfo = mdc.ItemInfo
type mdcItemIndex = mdc.ItemIndex

// mdcEligibleLibrary returns true only for the three library families that
// participate in MDC: JAV (R+18/JAV), 洋马 (大洋马) and 黄果短剧.
func mdcEligibleLibrary(name, rootPath string) bool { return mdc.EligibleLibrary(name, rootPath) }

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

func emptyMdcItemIndex() *mdcItemIndex { return mdc.EmptyItemIndex() }

// buildMdcItemIndex reads mdc_ng.db task index. It does not touch the cache lock.
func (s *Server) buildMdcItemIndex() *mdcItemIndex {
	if !s.mdcEnabled() {
		return mdc.EmptyItemIndex()
	}
	db, err := s.mdcDB()
	if err != nil {
		return mdc.EmptyItemIndex()
	}
	return mdc.BuildItemIndex(db)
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
	log.Printf("[mdc] item index warmed in %s (%d rel, %d num)", time.Since(start).Round(time.Millisecond), len(idx.Rel), len(idx.Num))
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
		if hit, ok := idx.Rel[lib+"/"+rel]; ok {
			return true, hit, true
		}
	}
	num := strings.ToUpper(strings.TrimSpace(mapStr(it, "num")))
	if num == "" {
		num = strings.ToUpper(strings.TrimSpace(numOf(mapStr(it, "title"))))
	}
	if num != "" {
		if hit, ok := idx.Num[num]; ok {
			return true, hit, true
		}
	}
	return true, mdcItemInfo{}, false
}

func applyMdcState(out map[string]any, eligible bool, info mdcItemInfo, linked bool) {
	mdc.ApplyState(out, eligible, info, linked)
}

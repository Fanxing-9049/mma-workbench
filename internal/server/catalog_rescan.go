package server

import (
	"log"
	"path/filepath"
	"sync/atomic"
	"time"
)

func (c *Catalog) invalidateItemsCache() {
	if c == nil || c.q == nil {
		return
	}
	c.q.Invalidate()
	if c.s != nil {
		c.s.bumpCacheGeneration()
	}
}

// invalidateGapCaches marks gap-workbench and MDC-derived caches stale after
// catalog content changes (e.g. MDC finished scraping and wrote poster/NFO).
func (c *Catalog) invalidateGapCaches(refreshMdc bool) {
	c.invalidateGapCachesMode(refreshMdc, false)
}

// invalidateGapCachesDeferred coalesces watcher-driven changes into one
// background gap snapshot rebuild instead of rebuilding per file event.
func (c *Catalog) invalidateGapCachesDeferred(refreshMdc bool) {
	c.invalidateGapCachesMode(refreshMdc, true)
}

func (c *Catalog) invalidateGapCachesMode(refreshMdc, deferred bool) {
	if c == nil || c.s == nil {
		return
	}
	if c.s.gaps != nil {
		if deferred {
			c.s.gapCacheClearDeferred()
		} else {
			c.s.gapCacheClear()
		}
	}
	c.s.invalidateStats()
	if refreshMdc && c.s.mdcEnabled() {
		c.s.refreshMdcItemIndex()
	} else {
		c.s.mdcItemC.Invalidate()
	}
}

func (c *Catalog) status() map[string]any {
	if c == nil || !c.enabled || c.db == nil {
		return map[string]any{"enabled": false}
	}
	var items, files, subs, notifs int64
	_ = c.db.QueryRow("select count(*) from item where deleted_at=0").Scan(&items)
	_ = c.db.QueryRow("select count(*) from media_file").Scan(&files)
	_ = c.db.QueryRow("select count(*) from subtitle").Scan(&subs)
	_ = c.db.QueryRow("select count(*) from notification where read=0").Scan(&notifs)
	c.statusMu.Lock()
	scanning := c.scanning
	scanLib := c.scanLib
	lastErr := c.lastScanErr
	lastScan := c.lastScanAt
	scannedDirs := c.scannedDirs
	scannedItems := c.scannedItems
	c.statusMu.Unlock()
	lastScanText := ""
	if lastScan > 0 {
		lastScanText = time.Unix(lastScan, 0).Format(time.RFC3339)
	}
	started := ""
	if !c.started.IsZero() {
		started = c.started.Format(time.RFC3339)
	}
	out := map[string]any{
		"enabled": true, "usable": atomic.LoadInt32(&c.usable) == 1,
		"items": items, "files": files, "subtitles": subs, "unread": notifs,
		"bootstrap_done": c.meta("bootstrap_done") == "1", "last_scan": lastScanText,
		"db": c.s.cfgSnap().CatalogDB, "started_at": started,
		"scanning": scanning, "current_lib": scanLib,
		"scanned_dirs": scannedDirs, "scanned_items": scannedItems,
	}
	if lastErr != "" {
		out["last_error"] = lastErr
	}
	return out
}

// rescan enqueues a background rescan. full ignores scan_dir mtimes; lib limits
// it to one library; item rescans a single public id.
func (c *Catalog) rescan(full bool, libName, itemID string) bool {
	if c == nil || !c.enabled || c.db == nil {
		return false
	}
	if itemID != "" {
		go func() { c.rescanItem(itemID) }()
		return true
	}
	var names []string
	if libName != "" {
		names = []string{libName}
	}
	return c.rescanLibs(full, names)
}

// rescanLibs enqueues a background rescan of only the named libraries (all
// when libNames is empty). Adding a library must not rescan every library.
func (c *Catalog) rescanLibs(full bool, libNames []string) bool {
	if c == nil || !c.enabled || c.db == nil {
		return false
	}
	names := append([]string{}, libNames...)
	go func() {
		_ = c.syncLibraries()
		libs := c.s.getLibraries()
		want := map[string]bool{}
		for _, n := range names {
			want[n] = true
		}
		scanned := 0
		for _, l := range libs {
			if len(want) > 0 && !want[l.Name] {
				continue
			}
			c.scanLibrary(l, full)
			scanned++
		}
		c.recomputeStats()
		c.ftsEnsure()
		c.invalidateGapCaches(true)
		log.Printf("[catalog] rescan done (%d libraries)", scanned)
	}()
	return true
}

func (c *Catalog) rescanItem(publicID string) bool {
	rows := c.queryMaps(`select i.rel_dir, l.name as lib, l.host_root from item i join library l on l.id=i.library_id where i.public_id=? limit 1`, publicID)
	if len(rows) == 0 {
		return false
	}
	libName := mapStr(rows[0], "lib")
	root := mapStr(rows[0], "host_root")
	rel := mapStr(rows[0], "rel_dir")
	lib, ok := c.s.catalogLibraryByName(libName)
	if !ok {
		return false
	}
	folder := root
	if rel != "" && rel != "." {
		folder = filepath.Join(root, rel)
	}
	c.scanFolder(lib, folder, true)
	c.updateLibStat(c.libraryID(lib.Name))
	c.invalidateGapCaches(true)
	return true
}

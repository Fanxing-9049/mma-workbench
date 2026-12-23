package server

import (
	"fmt"
	"log"
	"mma/internal/scanner"
	"mma/internal/store"
	"path/filepath"
	"strings"
	"time"
)

func (c *Catalog) scanStopped() bool {
	if c == nil || c.stopCh == nil {
		return false
	}
	select {
	case <-c.stopCh:
		return true
	default:
		return false
	}
}

func (c *Catalog) stopScans() {
	if c == nil {
		return
	}
	c.stopOnce.Do(func() {
		if c.stopCh != nil {
			close(c.stopCh)
		}
	})
}

func (c *Catalog) scanLibrary(lib Library, force bool) {
	if c == nil || c.db == nil {
		return
	}
	root := c.s.resolveHostPath(lib.Path)
	if root == "" || !store.DirExists(root) {
		return
	}
	root = filepath.Clean(root)
	c.scanMu.Lock()
	defer c.scanMu.Unlock()
	libID := c.syncLibraryRow(lib)
	if libID == 0 {
		return
	}
	start := time.Now()
	c.statusMu.Lock()
	c.scanning = true
	c.scanLib = lib.Name
	c.scannedDirs = 0
	c.scannedItems = 0
	c.lastScanErr = ""
	c.statusMu.Unlock()
	c.s.sseBroadcast("scan", map[string]any{"action": "start", "lib": lib.Name, "ts": start.Unix()})
	c.s.emit("info", "scan", "scan.start", "开始扫描媒体库: "+lib.Name, map[string]any{"lib": lib.Name})
	defer func() {
		dur := time.Since(start).Milliseconds()
		c.statusMu.Lock()
		c.scanning = false
		c.scanLib = ""
		c.lastScanAt = time.Now().Unix()
		c.lastScanDur = dur
		items := c.scannedItems
		scanErr := c.lastScanErr
		c.statusMu.Unlock()
		c.s.sseBroadcast("scan", map[string]any{"action": "done", "lib": lib.Name, "items": items, "ms": dur, "ts": time.Now().Unix()})
		lvl := "info"
		if scanErr != "" {
			lvl = "warn"
		}
		msg := fmt.Sprintf("扫描完成: %s (%d items, %s)", lib.Name, items, time.Duration(dur)*time.Millisecond)
		if scanErr != "" {
			msg = fmt.Sprintf("扫描完成但有告警: %s (%d items, %s): %s", lib.Name, items, time.Duration(dur)*time.Millisecond, scanErr)
		}
		c.s.emit(lvl, "scan", "scan.done", msg, map[string]any{"lib": lib.Name, "items": items, "ms": dur, "error": scanErr})
		log.Printf("[catalog] scan %s done in %s (%d items)", lib.Name, time.Duration(dur)*time.Millisecond, items)
	}()

	var changed bool
	seen, aborted := scanner.WalkVideoDirs(root, 4, c.scanStopped, func(dirpath, rel string, modTime int64) {
		c.statusMu.Lock()
		c.scannedDirs++
		c.statusMu.Unlock()
		if !force && c.scanDirUnchanged(libID, rel, modTime) {
			return
		}
		if _, err := c.indexFolder(lib, libID, root, dirpath, rel, force, false); err != nil {
			log.Printf("[catalog] index %s: %v", dirpath, err)
		} else {
			changed = true
		}
	})
	_ = aborted
	if aborted || c.scanStopped() {
		log.Printf("[catalog] scan %s aborted: server closing", lib.Name)
		return
	}
	if len(seen) == 0 {
		// An empty root usually means an unmounted disk or a broken mount
		// rather than an intentional wipe. Keep existing rows instead of
		// soft-deleting the whole library; a watcher event still handles
		// individual folder removals.
		var active int
		_ = c.db.QueryRow("select count(*) from item where library_id=? and deleted_at=0", libID).Scan(&active)
		if active > 0 {
			msg := fmt.Sprintf("empty scan skipped: 0 folders found, %d active items kept", active)
			c.statusMu.Lock()
			c.lastScanErr = msg
			c.statusMu.Unlock()
			log.Printf("[catalog] %s (%s)", msg, lib.Name)
			c.s.emit("warn", "scan", "scan.empty", msg, map[string]any{"lib": lib.Name, "active": active})
			c.updateLibStat(libID)
			return
		}
	}
	if n := c.reconcileMissing(libID, seen); n > 0 {
		changed = true
	}
	c.updateLibStat(libID)
	if changed {
		c.ftsRebuildLibrary(libID)
	}
}

// scanFolder reindexes one folder (used by the watcher). If the folder no
// longer exists its indexed subtree is soft-deleted.
func (c *Catalog) scanFolder(lib Library, folder string, force bool) {
	if c == nil || c.db == nil {
		return
	}
	defer c.invalidateGapCachesDeferred(false)
	root := filepath.Clean(c.s.resolveHostPath(lib.Path))
	folder = filepath.Clean(folder)
	if root == "" || !(folder == root || strings.HasPrefix(folder, root+string(filepath.Separator))) {
		return
	}
	c.scanMu.Lock()
	defer c.scanMu.Unlock()
	libID := c.syncLibraryRow(lib)
	if libID == 0 {
		return
	}
	if !store.DirExists(folder) {
		c.softDeleteFolder(lib, libID, root, folder)
		c.updateLibStat(libID)
		return
	}
	rel, err := filepath.Rel(root, folder)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	rel = filepath.ToSlash(rel)
	if rel == "" {
		rel = "."
	}
	if dirHasVideo(folder) {
		if _, err := c.indexFolder(lib, libID, root, folder, rel, true, true); err != nil {
			log.Printf("[catalog] reindex %s: %v", folder, err)
		}
		c.updateLibStat(libID)
		return
	}
	// A parent directory may have changed without holding videos itself:
	// scan its subtree up to depth 3 and reconcile removed folders.
	changed := false
	seen, aborted := scanner.WalkVideoDirs(folder, 3, c.scanStopped, func(dirpath, _ string, _ int64) {
		r, e := filepath.Rel(root, dirpath)
		if e != nil {
			return
		}
		r = filepath.ToSlash(r)
		if r == "" {
			r = "."
		}
		if _, e := c.indexFolder(lib, libID, root, dirpath, r, force, true); e == nil {
			changed = true
		}
	})
	if aborted {
		return
	}
	if c.scanStopped() {
		return
	}
	if len(seen) == 0 {
		c.softDeleteFolder(lib, libID, root, folder)
	} else {
		c.reconcileMissingPrefix(libID, rel, seen)
	}
	if changed {
		c.ftsRebuildLibrary(libID)
	}
	c.updateLibStat(libID)
}

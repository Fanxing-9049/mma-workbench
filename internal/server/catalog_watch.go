package server

import (
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
)

type catalogWatcher struct {
	w    *fsnotify.Watcher
	done chan struct{}
	once sync.Once
}

func (cw *catalogWatcher) close() {
	if cw == nil {
		return
	}
	cw.once.Do(func() {
		close(cw.done)
		_ = cw.w.Close()
	})
}

func (c *Catalog) watchRunning() bool {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	return c.watcher != nil
}

func (c *Catalog) setWatchEnabled(v bool) {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	c.watchEnabled = v
	if v {
		c.startWatchLocked()
	} else {
		c.stopWatchLocked()
	}
}

func (c *Catalog) startWatch() {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	c.startWatchLocked()
}

func (c *Catalog) startWatchLocked() {
	if c.watcher != nil {
		return
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		c.watchLastErr = "init: " + err.Error()
		log.Printf("[catalog] watcher init failed: %v", err)
		return
	}
	cw := &catalogWatcher{w: w, done: make(chan struct{})}
	c.watcher = cw
	c.watchStarted = time.Now()
	c.watchFailMu.Lock()
	c.watchFailed = map[string]string{}
	c.watchFailMu.Unlock()
	roots := c.collectWatchRoots()
	c.watchRoots = roots
	go c.watchLoop(cw)
	go c.watchAddAll(cw, roots)
	log.Printf("[catalog] watcher started (%d roots)", len(roots))
}

// collectWatchRoots resolves library roots without walking their contents.
func (c *Catalog) collectWatchRoots() []string {
	seen := map[string]bool{}
	roots := []string{}
	for _, l := range c.s.getLibraries() {
		root := c.s.resolveHostPath(l.Path)
		if root == "" || !store.DirExists(root) {
			continue
		}
		root = filepath.Clean(root)
		if seen[root] {
			continue
		}
		seen[root] = true
		roots = append(roots, root)
	}
	sort.Strings(roots)
	return roots
}

// watchAddAll registers inotify watches in the background. Walking large
// libraries synchronously inside an HTTP handler froze the settings UI.
func (c *Catalog) watchAddAll(cw *catalogWatcher, roots []string) {
	c.watchAddMu.Lock()
	defer c.watchAddMu.Unlock()
	for _, root := range roots {
		select {
		case <-cw.done:
			return
		default:
		}
		c.watchMu.Lock()
		current := c.watcher == cw
		c.watchMu.Unlock()
		if !current {
			return
		}
		c.addWatchDepth(cw.w, root, 0, 4)
	}
}

func (c *Catalog) stopWatchLocked() {
	if c.watcher == nil {
		return
	}
	c.watcher.close()
	c.watcher = nil
	log.Printf("[catalog] watcher stopped")
}

func (c *Catalog) refreshWatch() {
	if c == nil {
		return
	}
	c.watchMu.Lock()
	cw := c.watcher
	oldRoots := append([]string{}, c.watchRoots...)
	c.watchMu.Unlock()
	if cw == nil {
		return
	}
	go func() {
		roots := c.collectWatchRoots()
		old := map[string]bool{}
		for _, r := range oldRoots {
			old[r] = true
		}
		add := []string{}
		for _, r := range roots {
			if !old[r] {
				add = append(add, r)
			}
		}
		c.watchMu.Lock()
		if c.watcher != cw {
			c.watchMu.Unlock()
			return
		}
		c.watchRoots = roots
		c.watchMu.Unlock()
		if len(add) > 0 {
			c.watchAddAll(cw, add)
		}
	}()
}

func (c *Catalog) addWatchDepth(w *fsnotify.Watcher, root string, depth, maxDepth int) {
	root = filepath.Clean(root)
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || !d.IsDir() {
			return nil
		}
		if p != root {
			base := d.Name()
			if strings.HasPrefix(base, ".") || isCatalogExtraDir(base) {
				return filepath.SkipDir
			}
		}
		rel, e := filepath.Rel(root, p)
		if e == nil && rel != "." {
			parts := strings.Count(filepath.ToSlash(rel), "/")
			if parts >= maxDepth {
				return filepath.SkipDir
			}
		}
		if err := w.Add(p); err != nil {
			c.watchFailMu.Lock()
			c.watchFailed[p] = err.Error()
			c.watchFailMu.Unlock()
		}
		return nil
	})
}

func (c *Catalog) watchLoop(cw *catalogWatcher) {
	pending := map[string]time.Time{}
	tk := time.NewTicker(250 * time.Millisecond)
	defer tk.Stop()
	flush := func() {
		now := time.Now()
		due := []string{}
		for p, at := range pending {
			if now.Sub(at) < 350*time.Millisecond {
				continue
			}
			delete(pending, p)
			due = append(due, p)
		}
		if len(due) > 0 {
			c.processWatchPaths(cw, due)
		}
	}
	for {
		select {
		case <-cw.done:
			return
		case ev, ok := <-cw.w.Events:
			if !ok {
				return
			}
			c.watchMu.Lock()
			c.watchEvents++
			c.watchLastAt = time.Now()
			c.watchMu.Unlock()
			p := filepath.Clean(ev.Name)
			pending[p] = time.Now()
			if ev.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(p); err == nil && st.IsDir() {
					c.addWatchDepth(cw.w, p, 0, 3)
					// Also schedule children that appeared with the directory.
					_ = filepath.WalkDir(p, func(child string, d fs.DirEntry, e error) error {
						if e != nil || d == nil || !d.IsDir() {
							return nil
						}
						pending[filepath.Clean(child)] = time.Now()
						return nil
					})
				}
			}
		case err, ok := <-cw.w.Errors:
			if !ok {
				return
			}
			c.watchMu.Lock()
			c.watchLastErr = err.Error()
			c.watchMu.Unlock()
			log.Printf("[catalog] watcher error: %v", err)
		case <-tk.C:
			flush()
		}
	}
}

func (c *Catalog) libForPath(p string) (Library, string, bool) {
	p = filepath.Clean(p)
	var best Library
	bestRoot := ""
	for _, l := range c.s.getLibraries() {
		root := c.s.resolveHostPath(l.Path)
		if root == "" {
			continue
		}
		root = filepath.Clean(root)
		if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
			if len(root) > len(bestRoot) {
				best, bestRoot = l, root
			}
		}
	}
	if bestRoot == "" {
		return Library{}, "", false
	}
	return best, bestRoot, true
}

// watchTargets maps a batch of fsnotify paths to the directories that need a
// rescan. Events are coalesced per directory (a folder that receives 500 new
// files is rescanned once, not 500 times) and descendants covered by an
// ancestor target are dropped.
func (c *Catalog) watchTargets(paths []string) []string {
	dirs := map[string]bool{}
	addDir := func(p string) {
		if p != "" {
			dirs[filepath.Clean(p)] = true
		}
	}
	for _, raw := range paths {
		p := filepath.Clean(raw)
		_, root, ok := c.libForPath(p)
		if !ok {
			continue
		}
		base := filepath.Base(p)
		if p != root && (strings.HasPrefix(base, ".") || isCatalogExtraDir(base)) {
			continue
		}
		st, err := os.Stat(p)
		if err == nil && st.IsDir() {
			addDir(p)
			continue
		}
		low := strings.ToLower(base)
		relevant := nfopkg.HasVideoExt(low) || strings.HasSuffix(low, ".nfo") || isSubtitleFile(low) ||
			strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".webp")
		parent := filepath.Dir(p)
		if err != nil {
			// Removed path: a removed directory soft-deletes its subtree; a
			// removed media/NFO/subtitle file reindexes its parent.
			if relevant && (parent == root || strings.HasPrefix(parent, root+string(filepath.Separator))) {
				addDir(parent)
			} else {
				addDir(p)
			}
			continue
		}
		if !relevant {
			continue
		}
		if parent != root && !strings.HasPrefix(parent, root+string(filepath.Separator)) {
			continue
		}
		addDir(parent)
	}
	if len(dirs) == 0 {
		return nil
	}
	list := make([]string, 0, len(dirs))
	for d := range dirs {
		list = append(list, d)
	}
	sort.Strings(list)
	out := make([]string, 0, len(list))
	for _, d := range list {
		covered := false
		for up := filepath.Dir(d); ; up = filepath.Dir(up) {
			if up == d {
				break
			}
			if dirs[up] {
				covered = true
				break
			}
			if up == filepath.Dir(up) {
				break
			}
		}
		if !covered {
			out = append(out, d)
		}
	}
	return out
}

func (c *Catalog) processWatchPaths(cw *catalogWatcher, paths []string) {
	for _, dir := range c.watchTargets(paths) {
		lib, _, ok := c.libForPath(dir)
		if !ok {
			continue
		}
		c.scanFolder(lib, dir, true)
	}
}

func (c *Catalog) watchStatus() map[string]any {
	if c == nil {
		return map[string]any{"enabled": false}
	}
	c.watchMu.Lock()
	cw := c.watcher
	started := c.watchStarted
	events := c.watchEvents
	lastEvent := c.watchLastAt
	lastErr := c.watchLastErr
	roots := append([]string{}, c.watchRoots...)
	failed := map[string]string{}
	c.watchFailMu.Lock()
	for p, e := range c.watchFailed {
		failed[p] = e
	}
	c.watchFailMu.Unlock()
	configured := c.watchEnabled
	c.watchMu.Unlock()
	watches := 0
	if cw != nil {
		watches = len(cw.w.WatchList())
	}
	maxWatches := 0
	if b, err := os.ReadFile("/proc/sys/fs/inotify/max_user_watches"); err == nil {
		maxWatches, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	failedOut := make([]map[string]any, 0, len(failed))
	for p, e := range failed {
		failedOut = append(failedOut, map[string]any{"path": p, "error": e})
	}
	sort.Slice(failedOut, func(i, j int) bool {
		return failedOut[i]["path"].(string) < failedOut[j]["path"].(string)
	})
	out := map[string]any{
		"enabled": cw != nil, "configured": configured,
		"watches": watches, "max_user_watches": maxWatches,
		"roots": roots, "failed": failedOut, "failed_count": len(failedOut),
		"events": events,
	}
	if !started.IsZero() {
		out["started_at"] = started.Format(time.RFC3339)
	}
	if !lastEvent.IsZero() {
		out["last_event"] = lastEvent.Format(time.RFC3339)
	}
	if lastErr != "" {
		out["last_error"] = lastErr
	}
	return out
}

func (s *Server) catalogWatchStatus() map[string]any {
	c := s.ensureCatalog()
	if c == nil || !c.enabled {
		return map[string]any{"enabled": false}
	}
	return c.watchStatus()
}

func (s *Server) handleCatalogWatchStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.catalogWatchStatus())
}

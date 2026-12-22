package watch

import (
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"mma/internal/config"
	nfopkg "mma/internal/nfo"
	"mma/internal/store"
)

// Deps wires the watcher to server state.
type Deps struct {
	Libraries       func() []config.Library
	ResolveHostPath func(string) string
	ScanDir         func(lib config.Library, dir string)
	IsExtraDir      func(string) bool
	IsSubtitle      func(string) bool
}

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

// Service owns the fsnotify watcher state for all library roots.
type Service struct {
	deps Deps

	mu      sync.Mutex
	enabled bool
	watcher *catalogWatcher
	started time.Time
	events  int64
	lastAt  time.Time
	lastErr string
	roots   []string
	failed  map[string]string
	failMu  sync.Mutex
	addMu   sync.Mutex
}

// New builds a watcher service; enabled reflects the persisted setting.
func New(d Deps, enabled bool) *Service {
	return &Service{deps: d, enabled: enabled, failed: map[string]string{}}
}

// Enabled reports the configured watcher toggle.
func (s *Service) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

// Running reports whether a watcher is currently active.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.watcher != nil
}

// SetEnabled toggles the watcher and starts/stops it immediately.
func (s *Service) SetEnabled(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enabled = v
	if v {
		s.startLocked()
	} else {
		s.stopLocked()
	}
}

// Start starts the watcher if not already running.
func (s *Service) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startLocked()
}

// Stop stops the watcher without changing the configured toggle.
func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

func (s *Service) startLocked() {
	if s.watcher != nil {
		return
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		s.lastErr = "init: " + err.Error()
		log.Printf("[catalog] watcher init failed: %v", err)
		return
	}
	cw := &catalogWatcher{w: w, done: make(chan struct{})}
	s.watcher = cw
	s.started = time.Now()
	s.failMu.Lock()
	s.failed = map[string]string{}
	s.failMu.Unlock()
	roots := s.collectRoots()
	s.roots = roots
	go s.watchLoop(cw)
	go s.addAll(cw, roots)
	log.Printf("[catalog] watcher started (%d roots)", len(roots))
}

// collectRoots resolves library roots without walking their contents.
func (s *Service) collectRoots() []string {
	seen := map[string]bool{}
	roots := []string{}
	for _, l := range s.deps.Libraries() {
		root := s.deps.ResolveHostPath(l.Path)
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

// addAll registers inotify watches in the background. Walking large libraries
// synchronously inside an HTTP handler froze the settings UI.
func (s *Service) addAll(cw *catalogWatcher, roots []string) {
	s.addMu.Lock()
	defer s.addMu.Unlock()
	for _, root := range roots {
		select {
		case <-cw.done:
			return
		default:
		}
		s.mu.Lock()
		current := s.watcher == cw
		s.mu.Unlock()
		if !current {
			return
		}
		s.addWatchDepth(cw.w, root, 0, 4)
	}
}

func (s *Service) stopLocked() {
	if s.watcher == nil {
		return
	}
	s.watcher.close()
	s.watcher = nil
	log.Printf("[catalog] watcher stopped")
}

// Refresh rescans library roots and adds watches for newly added roots.
func (s *Service) Refresh() {
	s.mu.Lock()
	cw := s.watcher
	oldRoots := append([]string{}, s.roots...)
	s.mu.Unlock()
	if cw == nil {
		return
	}
	go func() {
		roots := s.collectRoots()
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
		s.mu.Lock()
		if s.watcher != cw {
			s.mu.Unlock()
			return
		}
		s.roots = roots
		s.mu.Unlock()
		if len(add) > 0 {
			s.addAll(cw, add)
		}
	}()
}

func (s *Service) addWatchDepth(w *fsnotify.Watcher, root string, depth, maxDepth int) {
	root = filepath.Clean(root)
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || !d.IsDir() {
			return nil
		}
		if p != root {
			base := d.Name()
			if strings.HasPrefix(base, ".") || s.deps.IsExtraDir(base) {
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
			s.failMu.Lock()
			s.failed[p] = err.Error()
			s.failMu.Unlock()
		}
		return nil
	})
}

func (s *Service) watchLoop(cw *catalogWatcher) {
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
			s.processPaths(cw, due)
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
			s.mu.Lock()
			s.events++
			s.lastAt = time.Now()
			s.mu.Unlock()
			p := filepath.Clean(ev.Name)
			pending[p] = time.Now()
			if ev.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(p); err == nil && st.IsDir() {
					s.addWatchDepth(cw.w, p, 0, 3)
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
			s.mu.Lock()
			s.lastErr = err.Error()
			s.mu.Unlock()
			log.Printf("[catalog] watcher error: %v", err)
		case <-tk.C:
			flush()
		}
	}
}

// LibForPath returns the most specific library containing p and its root.
func (s *Service) LibForPath(p string) (config.Library, string, bool) {
	p = filepath.Clean(p)
	var best config.Library
	bestRoot := ""
	for _, l := range s.deps.Libraries() {
		root := s.deps.ResolveHostPath(l.Path)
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
		return config.Library{}, "", false
	}
	return best, bestRoot, true
}

// Targets maps a batch of fsnotify paths to the directories that need a
// rescan. Events are coalesced per directory (a folder that receives 500 new
// files is rescanned once, not 500 times) and descendants covered by an
// ancestor target are dropped.
func (s *Service) Targets(paths []string) []string {
	dirs := map[string]bool{}
	addDir := func(p string) {
		if p != "" {
			dirs[filepath.Clean(p)] = true
		}
	}
	for _, raw := range paths {
		p := filepath.Clean(raw)
		_, root, ok := s.LibForPath(p)
		if !ok {
			continue
		}
		base := filepath.Base(p)
		if p != root && (strings.HasPrefix(base, ".") || s.deps.IsExtraDir(base)) {
			continue
		}
		st, err := os.Stat(p)
		if err == nil && st.IsDir() {
			addDir(p)
			continue
		}
		low := strings.ToLower(base)
		relevant := nfopkg.HasVideoExt(low) || strings.HasSuffix(low, ".nfo") || s.deps.IsSubtitle(low) ||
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

// ProcessPaths rescans every target directory derived from paths.
func (s *Service) ProcessPaths(paths []string) {
	s.processPaths(nil, paths)
}

func (s *Service) processPaths(cw *catalogWatcher, paths []string) {
	for _, dir := range s.Targets(paths) {
		lib, _, ok := s.LibForPath(dir)
		if !ok {
			continue
		}
		if s.deps.ScanDir != nil {
			s.deps.ScanDir(lib, dir)
		}
	}
}

// Status returns the /api/catalog/watch status payload.
func (s *Service) Status() map[string]any {
	s.mu.Lock()
	cw := s.watcher
	started := s.started
	events := s.events
	lastEvent := s.lastAt
	lastErr := s.lastErr
	roots := append([]string{}, s.roots...)
	failed := map[string]string{}
	s.failMu.Lock()
	for p, e := range s.failed {
		failed[p] = e
	}
	s.failMu.Unlock()
	configured := s.enabled
	s.mu.Unlock()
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

package server

import (
	"net/http"
)

func (c *Catalog) watchRunning() bool {
	if c == nil || c.watch == nil {
		return false
	}
	return c.watch.Running()
}

func (c *Catalog) setWatchEnabled(v bool) {
	if c == nil || c.watch == nil {
		return
	}
	c.watch.SetEnabled(v)
}

func (c *Catalog) startWatch() {
	if c == nil || c.watch == nil {
		return
	}
	c.watch.Start()
}

func (c *Catalog) refreshWatch() {
	if c == nil || c.watch == nil {
		return
	}
	c.watch.Refresh()
}

func (c *Catalog) libForPath(p string) (Library, string, bool) {
	if c == nil || c.watch == nil {
		return Library{}, "", false
	}
	return c.watch.LibForPath(p)
}

func (c *Catalog) watchTargets(paths []string) []string {
	if c == nil || c.watch == nil {
		return nil
	}
	return c.watch.Targets(paths)
}

func (c *Catalog) processWatchPaths(paths []string) {
	if c == nil || c.watch == nil {
		return
	}
	c.watch.ProcessPaths(paths)
}

func (c *Catalog) watchStatus() map[string]any {
	if c == nil || c.watch == nil {
		return map[string]any{"enabled": false}
	}
	return c.watch.Status()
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

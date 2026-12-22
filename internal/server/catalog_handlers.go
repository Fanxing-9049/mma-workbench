package server

import (
	"encoding/json"
	"fmt"
	"mma/internal/store"
	"net/http"
	"sort"
	"strings"
)

func (s *Server) handleCatalogStatus(w http.ResponseWriter, r *http.Request) {
	c := s.ensureCatalog()
	writeJSON(w, 200, c.status())
}

func (s *Server) handleCatalogRescan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeErr(w, 405, "method not allowed")
		return
	}
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		writeErr(w, 400, "catalog disabled")
		return
	}
	q := r.URL.Query()
	full := q.Get("full") == "1"
	libName := strings.TrimSpace(q.Get("lib"))
	itemID := strings.TrimSpace(q.Get("item"))
	if itemID != "" {
		ok := c.rescanItem(itemID)
		writeJSON(w, 200, map[string]any{"ok": ok, "item": itemID})
		return
	}
	c.rescan(full, libName, "")
	writeJSON(w, 200, map[string]any{"ok": true, "full": full, "lib": libName})
}

func (s *Server) handleCatalogItems(w http.ResponseWriter, r *http.Request) {
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		writeErr(w, 503, "catalog not ready")
		return
	}
	q := r.URL.Query()
	lib := strings.TrimSpace(q.Get("lib"))
	filter := q.Get("filter")
	if filter == "" {
		filter = "all"
	}
	term := strings.TrimSpace(q.Get("q"))
	page := parseLimit(q.Get("page"), 1)
	if page < 1 {
		page = 1
	}
	size := parseLimit(q.Get("size"), 24)
	writeJSON(w, 200, c.items(lib, filter, term, page, size, s.allowedLibraries(r)))
}

// handleCatalogWatch toggles the fsnotify watcher and persists catalog.watch.
func (s *Server) handleCatalogWatch(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.handleCatalogWatchStatus(w, r)
		return
	}
	if r.Method != http.MethodPost {
		writeErr(w, 405, "method not allowed")
		return
	}
	body, tooBig := readBody(r, 4096)
	if tooBig {
		writeErr(w, 413, "too large")
		return
	}
	req, ok := parseJSONBody(body)
	if !ok {
		writeErr(w, 400, "bad request")
		return
	}
	enabled, ok := req["enabled"].(bool)
	if !ok {
		writeErr(w, 400, "missing enabled")
		return
	}
	c := s.ensureCatalog()
	if c == nil || !c.enabled || c.db == nil {
		writeErr(w, 400, "catalog disabled")
		return
	}
	if err := s.setCatalogWatchSetting(enabled); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	c.setWatchEnabled(enabled)
	writeJSON(w, 200, s.catalogWatchStatus())
}

func (s *Server) setCatalogWatchSetting(enabled bool) error {
	return s.cfgStore.Update(func(d map[string]any) error {
		cat := store.AsMap(d["catalog"])
		if cat == nil {
			cat = map[string]any{}
		}
		cat["watch"] = enabled
		d["catalog"] = cat
		return nil
	})
}

// jsonStringArray is a small helper for NFO tag/genre/actor arrays.
func jsonStringArray(v any) string {
	arr, _ := v.([]string)
	if arr == nil {
		arr = []string{}
	}
	b, _ := json.Marshal(arr)
	return string(b)
}

func nfoStrings(m map[string]any, key string) []string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return []string{}
	}
	switch t := raw.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return []string{}
		}
		return []string{t}
	}
	return []string{}
}

func sortedStrings(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

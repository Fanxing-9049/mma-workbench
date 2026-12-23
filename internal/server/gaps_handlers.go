package server

import (
	"mma/internal/store"
	"net/http"
	"strings"
)

func (s *Server) handleGapStats(w http.ResponseWriter, r *http.Request) {
	if s.catUsable() == nil {
		writeErr(w, 503, "catalog not ready")
		return
	}
	s.westernRefreshGapCaches()
	writeJSON(w, 200, s.gapStats(firstOr(r.URL.Query(), "refresh", "") == "1"))
}

func (s *Server) handleGapItems(w http.ResponseWriter, r *http.Request) {
	if s.catUsable() == nil {
		writeErr(w, 503, "catalog not ready")
		return
	}
	s.westernRefreshGapCaches()
	lib := strings.TrimSpace(firstOr(r.URL.Query(), "lib", ""))
	f := firstOr(r.URL.Query(), "filter", "any")
	switch f {
	case "all", "poster", "overview", "ep_plot", "any", "mdc_unlinked", "mdc_linked", "mdc_failed", "western_all", "western_failed", "western_unknown", "western_missing", "western_done":
	default:
		f = "any"
	}
	term := strings.TrimSpace(firstOr(r.URL.Query(), "q", ""))
	page := store.ParseClampedInt(firstOr(r.URL.Query(), "page", ""), 1, 1, 100000)
	size := store.ParseClampedInt(firstOr(r.URL.Query(), "size", ""), 30, 1, 60)
	writeJSON(w, 200, s.gapItems(lib, f, term, page, size))
}

// ---- batch re-scrape queue ----

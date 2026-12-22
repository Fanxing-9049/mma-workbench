package server

import (
	"net/http"
	"strings"
)

func (s *Server) embyImage(w http.ResponseWriter, r *http.Request, id, kind string) {
	kindLow := strings.ToLower(kind)
	pub := ""
	switch {
	case strings.HasPrefix(id, "sr_"):
		lib, key, ok := embyParseSeriesID(id)
		if ok {
			rows := s.embySeriesRows(r, lib, key)
			if len(rows) > 0 {
				pub = mapStr(rows[0], "public_id")
			}
		}
	case strings.HasPrefix(id, "ep_"):
		pub, _, _ = embyParseEpisodeID(id)
	case strings.HasPrefix(id, "se_"):
		if lib, key, season, ok := embyParseSeasonID(id); ok {
			for _, row := range s.embySeriesRows(r, lib, key) {
				if embySeasonNo(row) == season {
					pub = mapStr(row, "public_id")
					if mapInt64Must(row, "has_poster") == 1 {
						break
					}
				}
			}
		} else {
			pub = strings.TrimPrefix(id, "se_")
		}
	case strings.HasPrefix(id, "mv_"):
		pub = strings.TrimPrefix(id, "mv_")
	default:
		pub = id
	}
	if pub == "" {
		writeText(w, 404, "not found")
		return
	}
	if s.denyItemAccess(w, r, pub, false) {
		return
	}
	if kindLow == "primary" || kindLow == "poster" {
		s.handleCatalogPoster(w, r, pub, "")
		return
	}
	if kindLow == "backdrop" || kindLow == "thumb" {
		s.handleCatalogImage(w, r, pub, "backdrop")
		return
	}
	writeText(w, 404, "not found")
}

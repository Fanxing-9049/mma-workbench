package server

import (
	"fmt"
	"sort"
	"strings"

	"mma/internal/home"
)

func (s *Server) homeCachesClear() {
	s.homeC.Clear()
}

// ---- home / history / favorites ----

func (s *Server) homeSvc() *home.Service {
	return home.New(home.Deps{
		UserQueryMaps: s.userQueryMaps,
		CatQueryMaps:  s.catQueryMaps,
		CatCount: func(q string, args ...any) int64 {
			c := s.catUsable()
			if c == nil || c.db == nil {
				return 0
			}
			var n int64
			_ = c.db.QueryRow(q, args...).Scan(&n)
			return n
		},
		ItemRowsByIDs: s.catItemRowsByIDs,
		ItemMap: func(row map[string]any) map[string]any {
			c := s.catUsable()
			if c == nil {
				return row
			}
			return c.catalogItemMap(row)
		},
		CatalogUsable: func() bool { return s.catUsable() != nil },
	})
}

func (s *Server) catalogPlayHistory(limit int, userKey string, allowed map[string]bool) map[string]any {
	return s.homeSvc().PlayHistory(limit, userKey, allowed)
}

func (s *Server) catalogFavorites(page, size int, term, userKey string, allowed map[string]bool) map[string]any {
	return s.homeSvc().Favorites(page, size, term, userKey, allowed)
}

func allowedLibFingerprint(allowed map[string]bool) string {
	if allowed == nil {
		return "*"
	}
	if len(allowed) == 0 {
		return "!"
	}
	names := make([]string, 0, len(allowed))
	for n, ok := range allowed {
		if ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return strings.Join(names, "\x00")
}

func (s *Server) catalogGeneration() uint64 {
	c := s.catUsable()
	if c == nil || c.q == nil {
		return 0
	}
	return c.q.Generation()
}

func (s *Server) catalogHomeLatest(limit int, allowed map[string]bool) map[string]any {
	key := fmt.Sprintf("latest|%d|%s|%d", limit, allowedLibFingerprint(allowed), s.catalogGeneration())
	if v := s.homeC.Rows(key); v != nil {
		return v
	}
	v := s.homeSvc().Latest(limit, allowed)
	s.homeC.SetRows(key, v)
	return v
}

func (s *Server) catalogHomeContinue(limit int, userKey string, allowed map[string]bool) map[string]any {
	return s.homeSvc().Continue(limit, userKey, allowed)
}

func (s *Server) catalogHomeHero(limit int, allowed map[string]bool) map[string]any {
	key := fmt.Sprintf("hero|%d|%s|%d", limit, allowedLibFingerprint(allowed), s.catalogGeneration())
	if v := s.homeC.Rows(key); v != nil {
		return v
	}
	v := s.homeSvc().Hero(limit, allowed)
	s.homeC.SetRows(key, v)
	return v
}

func (s *Server) catalogHomeLibLatest(libname string, limit int, allowed map[string]bool) map[string]any {
	return s.homeSvc().LibLatest(libname, limit, allowed)
}

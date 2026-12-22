package server

import "mma/internal/home"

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

func (s *Server) catalogHomeLatest(limit int, allowed map[string]bool) map[string]any {
	return s.homeSvc().Latest(limit, allowed)
}

func (s *Server) catalogHomeContinue(limit int, userKey string, allowed map[string]bool) map[string]any {
	return s.homeSvc().Continue(limit, userKey, allowed)
}

func (s *Server) catalogHomeHero(limit int, allowed map[string]bool) map[string]any {
	return s.homeSvc().Hero(limit, allowed)
}

func (s *Server) catalogHomeLibLatest(libname string, limit int, allowed map[string]bool) map[string]any {
	return s.homeSvc().LibLatest(libname, limit, allowed)
}

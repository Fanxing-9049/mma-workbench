package server

// Exported helpers used by cmd/mma.

func (s *Server) StatsRefresher(stop <-chan struct{}) { s.statsRefresher(stop) }
func (s *Server) ResolveFeatures() map[string]any     { return s.resolveFeatures() }
func (s *Server) EmbyDBOk() bool                      { return s.embyDBOk() }
func (s *Server) Close() {
	s.whMu.Lock()
	stop := s.whStop
	s.whMu.Unlock()
	if stop != nil {
		select {
		case <-stop:
		default:
			close(stop)
		}
	}
	s.mdcWatchMu.Lock()
	stopMDC := s.mdcWatchStop
	s.mdcWatchMu.Unlock()
	if stopMDC != nil {
		select {
		case <-stopMDC:
		default:
			close(stopMDC)
		}
	}
	if s.cat != nil {
		s.cat.stopScans()
		s.cat.watchMu.Lock()
		s.cat.stopWatchLocked()
		s.cat.watchMu.Unlock()
		if s.cat.db != nil {
			_ = s.cat.db.Close()
		}
	}
	if s.auth != nil && s.auth.db != nil {
		_ = s.auth.db.Close()
	}
	s.closeDBs()
}

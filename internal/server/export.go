package server

// Exported helpers used by cmd/mma.

func (s *Server) StatsRefresher(stop <-chan struct{}) { s.statsRefresher(stop) }
func (s *Server) ResolveFeatures() map[string]any     { return s.resolveFeatures() }
func (s *Server) EmbyDBOk() bool                      { return s.embyDBOk() }
func (s *Server) Close() {
	if s.gaps != nil {
		s.gaps.Close()
	}
	s.wh.Close()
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
		if s.cat.watch != nil {
			s.cat.watch.Stop()
		}
		if s.cat.db != nil {
			_ = s.cat.db.Close()
		}
	}
	if s.auth != nil && s.auth.db != nil {
		_ = s.auth.db.Close()
	}
	if s.hls != nil {
		s.hls.Close()
	}
	s.closeDBs()
}

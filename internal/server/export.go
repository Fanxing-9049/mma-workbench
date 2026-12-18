package server

// Exported helpers used by cmd/mma.

func (s *Server) StatsRefresher(stop <-chan struct{}) { s.statsRefresher(stop) }
func (s *Server) ResolveFeatures() map[string]any     { return s.resolveFeatures() }
func (s *Server) EmbyDBOk() bool                      { return s.embyDBOk() }
func (s *Server) Close()                              { s.closeDBs() }

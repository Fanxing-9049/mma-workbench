package server

import (
	"mma/internal/config"
	"mma/internal/libcfg"
)

func (s *Server) libService() *libcfg.Service {
	if s.libcfg != nil {
		return s.libcfg
	}
	s.libcfg = libcfg.NewService(func() config.Config { return s.cfg }, s.cfgStore)
	return s.libcfg
}

// ---- path mapping ----

// hostPath maps a container/display path prefix to its host path.
func (s *Server) hostPath(p string) string { return s.libService().HostPath(p) }

// hostPathRoot returns the mapped host path and the matched host root prefix.
func (s *Server) hostPathRoot(p string) (string, string, bool) {
	return s.libService().HostPathRoot(p)
}

func (s *Server) embyHost(p string) string { return s.libService().EmbyHost(p) }

// containerPath maps a host path back to its container/display prefix (e.g. /av1/...).
func (s *Server) containerPath(p string) string { return s.libService().ContainerPath(p) }

func (s *Server) resolveHostPath(p string) string { return s.libService().ResolveHostPath(p) }

// ---- libraries ----

func (s *Server) defaultLibraries() []Library { return s.libService().DefaultLibraries() }

func (s *Server) normalizeLibPath(p, source string) (string, bool) {
	return s.libService().NormalizeLibPath(p, source)
}

func (s *Server) cleanLib(x any) (Library, bool) { return s.libService().CleanLib(x) }

func (s *Server) getLibraries() []Library { return s.libService().GetLibraries() }

func (s *Server) saveLibraries(libs []Library) bool { return s.libService().SaveLibraries(libs) }

func (s *Server) libsState() map[string]any { return s.libService().LibsState() }

func (s *Server) embyPageLibraries() []Library { return s.libService().EmbyPageLibraries() }

func (s *Server) embyLibsWhere(libs []Library) (string, []any) {
	return s.libService().EmbyLibsWhere(libs)
}

func (s *Server) libOfPath(p string, libs []Library) string {
	return s.libService().LibOfPath(p, libs)
}

func (s *Server) embyLibName(p string) string { return s.libService().EmbyLibName(p) }

// ---- fs browse ----

func (s *Server) fsRoots() []map[string]any { return s.libService().FsRoots() }

func (s *Server) displayToHost(p string) (string, string, bool) {
	return s.libService().DisplayToHost(p)
}

func (s *Server) fsBrowse(root string) map[string]any { return s.libService().FsBrowse(root) }

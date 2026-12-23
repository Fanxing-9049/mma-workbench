package server

import (
	"mma/internal/config"
	"mma/internal/folder"
)

// FolderItem is one entry of a folder-based media library.
type FolderItem = folder.Item

// scanEntry is a cached folder-library scan.
type scanEntry = folder.ScanEntry

// scanCache owns the folder-library scan entries keyed by root path.
type scanCache = folder.ScanCache

func (s *Server) folderService() *folder.Service {
	if s.folder != nil {
		return s.folder
	}
	s.folder = folder.NewService(folder.Deps{
		Libraries:       s.getLibraries,
		ResolveHostPath: s.resolveHostPath,
		Progress: func(k, v string) int64 {
			if s.prog == nil {
				return 0
			}
			return s.prog.get(k, v)
		},
		EmbyMediaHost: func() string { return s.cfgSnap().EmbyMediaHost },
	})
	return s.folder
}

// scanFolderLibrary mirrors scan_folder_library(lib, limit).
// Returns the full response map (items truncated to limit).
func (s *Server) scanFolderLibrary(lib config.Library, limit int) map[string]any {
	return s.folderService().ScanLibrary(lib, limit)
}

func (s *Server) folderLibByName(name string) (config.Library, bool) {
	return s.folderService().LibByName(name)
}

func (s *Server) clearLibScan() {
	s.folderService().ClearScan()
}

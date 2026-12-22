package server

import "mma/internal/folder"

// folderPlay mirrors folder_play(libname, rel, ver_file).
func (s *Server) folderPlay(libname, rel, verFile string) (map[string]any, error) {
	return s.folderService().Play(libname, rel, verFile)
}

// folderDetail mirrors folder_detail(libname, rel).
func (s *Server) folderDetail(libname, rel string) map[string]any {
	return s.folderService().Detail(libname, rel)
}

func nfoList(nfo map[string]any, key string) []string {
	return folder.NfoList(nfo, key)
}

// folderFileBytes mirrors folder_file_bytes: only images inside the library root.
func (s *Server) folderFileBytes(libname, rel, p string) []byte {
	return s.folderService().FileBytes(libname, rel, p)
}

// libPosterBytes mirrors lib_poster_bytes.
func (s *Server) libPosterBytes(libname, rel string) []byte {
	return s.folderService().PosterBytes(libname, rel)
}

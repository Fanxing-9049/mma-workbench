package server

// folderLibraryItems lists one page of a folder library.
func (s *Server) folderLibraryItems(libname string, page, size int) (map[string]any, bool) {
	return s.folderService().LibraryItems(libname, page, size)
}

// folderLibLookup mirrors _folder_lib_lookup.
func (s *Server) folderLibLookup(libname, rel string) (*Library, string, []FolderItem, int, *FolderItem, bool) {
	return s.folderService().LibLookup(libname, rel)
}

// folderItemVersions mirrors folder_item_versions(it).
func (s *Server) folderItemVersions(it *FolderItem) []map[string]any {
	return s.folderService().ItemVersions(it)
}

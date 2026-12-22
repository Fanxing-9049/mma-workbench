package emby

// VirtualFolder describes one library exposed through /emby/Library/VirtualFolders.
type VirtualFolder struct {
	Name           string
	PublicID       string
	CollectionType string
	Path           string
}

// VirtualFolders builds the GET /emby/Library/VirtualFolders response.
func VirtualFolders(libs []VirtualFolder) []map[string]any {
	out := make([]map[string]any, 0, len(libs))
	for _, l := range libs {
		out = append(out, map[string]any{
			"Name": l.Name, "Id": "lib_" + l.PublicID, "Guid": "",
			"CollectionType": l.CollectionType,
			"Locations":      []string{l.Path},
			"ItemId":         "lib_" + l.PublicID,
			"LibraryOptions": map[string]any{"Enabled": true, "EnableRealtimeMonitor": false},
		})
	}
	return out
}

// DisplayPreferences builds the GET /emby/DisplayPreferences/{id} response.
func DisplayPreferences(id, client string) map[string]any {
	prefs := map[string]any{
		"Id": id, "ViewType": "", "SortBy": "SortName", "SortOrder": "Ascending",
		"RememberIndexing": false, "PrimaryImageHeight": 220, "PrimaryImageWidth": 155,
		"ScrollDirection": "Horizontal", "ShowBackdrop": true, "ShowSidebar": true,
		"CustomPrefs": map[string]any{},
	}
	if client != "" {
		prefs["Client"] = client
	}
	return prefs
}

package emby

import "mma/internal/catalog"

// LibView is one library row for /emby/Users/{id}/Views.
type LibView struct {
	Name           string
	PublicID       string
	CollectionType string
}

// LibViews builds the /emby/Users/{id}/Views payload.
func LibViews(libs []LibView, serverID string) map[string]any {
	items := make([]map[string]any, 0, len(libs))
	for _, l := range libs {
		items = append(items, map[string]any{
			"Name": l.Name, "Id": "lib_" + l.PublicID, "Guid": "",
			"Type": "CollectionFolder", "CollectionType": l.CollectionType,
			"ServerId": serverID, "ImageTags": map[string]any{}, "BackdropImageTags": []string{},
		})
	}
	return map[string]any{"Items": items, "TotalRecordCount": len(items), "StartIndex": 0, "HasMore": false}
}

// LibCollectionTypes classifies libraries from grouped item/media_file counts:
// rows carry "name", "sc" (series items) and "mc" (movie items). A library with
// only series is "tvshows", only movies is "movies", mixed is "".
func LibCollectionTypes(rows []map[string]any) map[string]string {
	m := map[string]string{}
	for _, row := range rows {
		sc := catalog.MapInt64Must(row, "sc")
		mc := catalog.MapInt64Must(row, "mc")
		t := "movies"
		if sc > 0 && mc == 0 {
			t = "tvshows"
		} else if sc > 0 && mc > 0 {
			t = ""
		}
		m[catalog.MapStr(row, "name")] = t
	}
	return m
}

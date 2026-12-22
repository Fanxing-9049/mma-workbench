package access

import "mma/internal/catalog"

// LibraryFromRows returns the "lib" column of the first row, or "".
func LibraryFromRows(rows []map[string]any) string {
	if len(rows) == 0 {
		return ""
	}
	return catalog.MapStr(rows[0], "lib")
}

// StrmURLIndex builds a strm URL -> library name map from rows carrying "u"
// and "lib" (first occurrence wins).
func StrmURLIndex(rows []map[string]any) map[string]string {
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		if v := catalog.MapStr(r, "u"); v != "" {
			if _, ok := m[v]; !ok {
				m[v] = catalog.MapStr(r, "lib")
			}
		}
	}
	return m
}

// StrmURLIndexLegacy builds the index for databases not yet backfilled from
// rows carrying "host_path" and "lib", reading each .strm file via read.
func StrmURLIndexLegacy(rows []map[string]any, read func(string) string) map[string]string {
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		if v := read(catalog.MapStr(r, "host_path")); v != "" {
			if _, ok := m[v]; !ok {
				m[v] = catalog.MapStr(r, "lib")
			}
		}
	}
	return m
}

// StrmURLSet collects the non-empty URLs read from .strm host paths.
func StrmURLSet(paths []string, read func(string) string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		if v := read(p); v != "" {
			set[v] = true
		}
	}
	return set
}

// StrmBackfillUpdate is one media_file.strm_url update.
type StrmBackfillUpdate struct {
	ID  int64
	URL string
}

// StrmBackfillPlan resolves the .strm URL for each row carrying "id" and
// "host_path". Rows whose file yields no URL are counted in skipped.
func StrmBackfillPlan(rows []map[string]any, read func(string) string) (updates []StrmBackfillUpdate, skipped int) {
	updates = make([]StrmBackfillUpdate, 0, len(rows))
	for _, r := range rows {
		u := read(catalog.MapStr(r, "host_path"))
		if u == "" {
			skipped++
			continue
		}
		updates = append(updates, StrmBackfillUpdate{ID: catalog.MapInt64Must(r, "id"), URL: u})
	}
	return updates, skipped
}

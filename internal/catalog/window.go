package catalog

import (
	"path/filepath"
	"strings"
)

// PickFile chooses the media_file row for a requested version selector: exact
// rel_path, then host_path, then unique base-name match, else the first row.
func PickFile(files []map[string]any, ver string) map[string]any {
	if len(files) == 0 {
		return nil
	}
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return files[0]
	}
	want := filepath.ToSlash(ver)
	for _, f := range files {
		if filepath.ToSlash(MapStr(f, "rel_path")) == want {
			return f
		}
	}
	for _, f := range files {
		if filepath.ToSlash(MapStr(f, "host_path")) == want {
			return f
		}
	}
	wb := filepath.Base(ver)
	var found map[string]any
	n := 0
	for _, f := range files {
		if filepath.Base(filepath.ToSlash(MapStr(f, "rel_path"))) == wb {
			found = f
			n++
		}
	}
	if n == 1 {
		return found
	}
	return files[0]
}

// WindowStart computes the SQL offset for a playlist window: offset >= 0 is an
// absolute start clamped to total, offset < 0 centers the window (limit/3
// before pos) and clamps to [0, total-limit].
func WindowStart(pos, total, limit, offset int) int {
	start := pos - limit/3
	if offset >= 0 {
		start = offset
		if start > total {
			start = total
		}
		return start
	}
	if start < 0 {
		start = 0
	}
	if start+limit > total {
		start = total - limit
		if start < 0 {
			start = 0
		}
	}
	return start
}

// WindowIndex locates the current item inside a fetched window. It uses the
// arithmetic index pos-start when the row matches, else scans rows. ok is
// false when the item is absent and the window was centered (offset < 0).
func WindowIndex(rows []map[string]any, pub string, pos, start, offset int) (idx int, ok bool) {
	idx = pos - start
	if idx < 0 || idx >= len(rows) || MapStr(rows[idx], "id") != pub {
		idx = -1
		for i, x := range rows {
			if MapStr(x, "id") == pub {
				idx = i
				break
			}
		}
		if idx < 0 && offset < 0 {
			return idx, false
		}
	}
	return idx, true
}

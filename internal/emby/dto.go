package emby

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"mma/internal/catalog"
)

// SeriesKeyOf returns the grouping key for a catalog row.
func SeriesKeyOf(row map[string]any) string {
	if k := strings.TrimSpace(catalog.MapStr(row, "series_key")); k != "" {
		return k
	}
	return catalog.SeriesKeyForItem(catalog.MapStr(row, "title"), catalog.MapStr(row, "rel_dir"))
}

// SeriesNameOf returns the display series title for a catalog row.
func SeriesNameOf(row map[string]any) string {
	return catalog.SeriesTitle(catalog.MapStr(row, "title"), catalog.MapStr(row, "rel_dir"))
}

// SeasonNo returns the season number stored on the row.
func SeasonNo(row map[string]any) int {
	return int(catalog.MapInt64Must(row, "season_no"))
}

// SeasonName renders the Emby season name.
func SeasonName(season int) string {
	if season <= 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %d", season)
}

// SeriesGroup is one series with its contributing catalog rows.
type SeriesGroup struct {
	Key  string
	Rows []map[string]any
}

// GroupSeries groups rows (with episodes) by library and series key.
func GroupSeries(rows []map[string]any) []SeriesGroup {
	idx := map[string]int{}
	out := []SeriesGroup{}
	for _, row := range rows {
		if catalog.MapInt64Must(row, "ec") == 0 {
			continue
		}
		lib := catalog.MapStr(row, "lib")
		key := SeriesKeyOf(row)
		gk := lib + "\x00" + key
		if i, ok := idx[gk]; ok {
			out[i].Rows = append(out[i].Rows, row)
			continue
		}
		idx[gk] = len(out)
		out = append(out, SeriesGroup{Key: gk, Rows: []map[string]any{row}})
	}
	return out
}

// Date formats a unix timestamp as an Emby ISO timestamp.
func Date(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("2006-01-02T15:04:05.0000000Z")
}

// DateCreated always returns a parseable ISO timestamp: Emby Web's item page
// passes item.DateCreated to Date.parse and throws RangeError("Invalid time
// value") when it is missing, which aborts playback with "播放错误".
func DateCreated(row map[string]any) string {
	if ts := catalog.MapInt64Must(row, "date_created"); ts > 0 {
		return Date(ts)
	}
	if ts := catalog.MapInt64Must(row, "premiere_date"); ts > 0 {
		return Date(ts)
	}
	return "1970-01-01T00:00:00.0000000Z"
}

// Page slices items into the Emby QueryResult envelope.
func Page(items []map[string]any, start, limit int) map[string]any {
	total := len(items)
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := items[start:end]
	if page == nil {
		page = []map[string]any{}
	}
	return map[string]any{"Items": page, "TotalRecordCount": total, "StartIndex": start, "HasMore": end < total}
}

// TypesUnsupported reports IncludeItemTypes values MMA never returns
// (BoxSet/Playlist/Audio/...). Emby Web queries these on home; answering them
// directly avoids a full-catalog scan for an empty result.
func TypesUnsupported(types string) bool {
	for _, t := range strings.Split(types, ",") {
		switch strings.TrimSpace(t) {
		case "boxset", "playlist", "musicalbum", "audio", "musicvideo", "photo":
		default:
			return false
		}
	}
	return true
}

// SortEpisodes orders episode DTOs by season then episode number.
func SortEpisodes(eps []map[string]any) {
	sort.SliceStable(eps, func(i, j int) bool {
		si, _ := eps[i]["ParentIndexNumber"].(int)
		sj, _ := eps[j]["ParentIndexNumber"].(int)
		if si == sj {
			ei, _ := eps[i]["IndexNumber"].(int)
			ej, _ := eps[j]["IndexNumber"].(int)
			return ei < ej
		}
		return si < sj
	})
}

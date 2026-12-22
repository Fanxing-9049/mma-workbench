package emby

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"mma/internal/catalog"
)

func jsonStrArr(s string) []string {
	out := []string{}
	if s != "" {
		_ = json.Unmarshal([]byte(s), &out)
	}
	return out
}

// GenreNames returns the sorted unique trimmed genres across item rows
// (rows carry a JSON "genres" column).
func GenreNames(rows []map[string]any) []string {
	seen := map[string]bool{}
	for _, row := range rows {
		for _, g := range jsonStrArr(catalog.MapStr(row, "genres")) {
			g = strings.TrimSpace(g)
			if g != "" {
				seen[g] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for g := range seen {
		names = append(names, g)
	}
	sort.Strings(names)
	return names
}

// GenreItems builds Emby Genre items for the given sorted names.
func GenreItems(names []string, serverID string) []map[string]any {
	items := make([]map[string]any, 0, len(names))
	for _, g := range names {
		items = append(items, map[string]any{
			"Name": g, "Id": g, "Type": "Genre", "IsFolder": true,
			"ServerId": serverID,
		})
	}
	return items
}

// FilterFacets returns sorted unique genres and years (descending as strings)
// for /Items/Filters.
func FilterFacets(rows []map[string]any) (genres, years []string) {
	genres = GenreNames(rows)
	ys := map[string]bool{}
	for _, row := range rows {
		if y := catalog.MapInt64Must(row, "year"); y > 0 {
			ys[strconv.FormatInt(y, 10)] = true
		}
	}
	years = make([]string, 0, len(ys))
	for y := range ys {
		years = append(years, y)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(years)))
	return genres, years
}

// CountsPayload builds the GET /emby/Items/Counts response.
func CountsPayload(movies, series, episodes int) map[string]any {
	return map[string]any{
		"MovieCount": movies, "SeriesCount": series, "EpisodeCount": episodes,
		"ArtistCount": 0, "AlbumCount": 0, "SongCount": 0, "BoxSetCount": 0, "BookCount": 0, "ItemCount": movies + series + episodes,
	}
}

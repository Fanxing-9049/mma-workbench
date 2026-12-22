package emby

import (
	"strings"
	"time"

	"mma/internal/catalog"
	"mma/internal/store"
)

// DetailFields are the derived text fields of an Emby item detail response.
type DetailFields struct {
	Name     string
	Plot     string
	Year     any
	Premiere string
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// DetailFieldsFor derives name/plot/year/premiere from an Emby row and the
// folder NFO map, keeping the legacy fallback order.
func DetailFieldsFor(row, nfo map[string]any) DetailFields {
	plot := strings.TrimSpace(catalog.MapStr(row, "Overview"))
	if plot == "" {
		plot = orEmpty(nfo["plot"])
	}
	if plot == "" {
		plot = orEmpty(nfo["outline"])
	}
	plot = store.CleanPlot(plot)
	var year any = row["ProductionYear"]
	if !store.PyTruthy(year) {
		if ny := orEmpty(nfo["year"]); ny != "" && digitsOnly(ny) {
			year = ny
		} else {
			year = ""
		}
	}
	premiere := orEmpty(nfo["premiered"])
	if pd := row["PremiereDate"]; pd != nil {
		switch t := pd.(type) {
		case int64:
			if t != 0 {
				premiere = time.Unix(t, 0).Format("2006-01-02")
			}
		case float64:
			if t != 0 {
				premiere = time.Unix(int64(t), 0).Format("2006-01-02")
			}
		}
	}
	name := catalog.MapStr(row, "Name")
	if name == "" {
		name = orEmpty(nfo["title"])
	}
	return DetailFields{Name: name, Plot: plot, Year: year, Premiere: premiere}
}

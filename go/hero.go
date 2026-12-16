package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func handleHomeHero(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(queryParam(r, "limit", "8"))
	sendJSON(w, 200, homeHero(limit))
}

func homeHero(limit int) map[string]any {
	return homeCacheGet(fmt.Sprintf("hero:v2:%d", limit), 3*time.Minute, func() map[string]any {
		return homeHeroLoad(limit)
	})
}

func homeHeroLoad(limit int) map[string]any {
	if catalogUsableNow() {
		return catalogHomeHero(limit)
	}
	if limit < 4 {
		limit = 4
	}
	if limit > 16 {
		limit = 16
	}
	now := time.Now()
	cutoff := now.Add(-7 * 24 * time.Hour).Unix()
	cutoffDate := time.Unix(cutoff, 0).Format("2006-01-02")
	empty := map[string]any{"items": []map[string]any{}, "ts": float64(now.Unix()), "sid": ""}

	elibs := embyPageLibraries()
	items := []map[string]any{}
	seen := map[string]bool{}
	if embyDBOK() && len(elibs) > 0 {
		conds := []string{}
		args := []any{}
		for _, l := range elibs {
			conds = append(conds, "Path like ?")
			args = append(args, strings.TrimRight(l.Path, "/")+"/%")
		}
		baseWhere := "type=5 and (" + strings.Join(conds, " or ") + ") and Images like '%Primary%'"
		q := "select Id, Name, Path, DateCreated, Overview, ProductionYear, RunTimeTicks, Images from MediaItems where " + baseWhere + " and DateCreated >= ? order by DateCreated desc limit 300"
		if rows, err := queryMaps(EmbyDB, q, append(args, cutoff)...); err == nil {
			for _, row := range rows {
				nm := str(row["Name"])
				if nm == "" || seen[nm] {
					continue
				}
				seen[nm] = true
				id := str(row["Id"])
				ts := intval(row["DateCreated"])
				date := ""
				if ts > 0 {
					date = time.Unix(ts, 0).Format("2006-01-02")
				}
				poster := fmt.Sprintf("/api/emby/poster?id=%s&v=2", id)
				bg := poster
				if strings.Contains(str(row["Images"]), "Backdrop") {
					bg = fmt.Sprintf("/api/emby/image?id=%s&kind=backdrop", id)
				}
				plot := cleanPlot(str(row["Overview"]))
				runtime := ""
				if dur := intval(row["RunTimeTicks"]); dur > 0 {
					mins := int(dur / 600000000)
					if mins > 0 {
						runtime = strconv.Itoa(mins)
					}
				}
				year := ""
				if py := intval(row["ProductionYear"]); py > 0 {
					year = strconv.Itoa(int(py))
				}
				items = append(items, map[string]any{
					"id": id, "name": nm, "lib": libOfPath(str(row["Path"]), elibs), "date": date,
					"num": numOf(nm), "poster": poster, "bg": bg, "plot": plot,
					"year": year, "runtime": runtime, "studio": "", "tags": []string{},
				})
				if len(items) >= limit {
					break
				}
			}
		}
	}
	for _, it := range localAllItems(80) {
		if d := str(it["date"]); d != "" && d < cutoffDate {
			continue
		}
		nm := str(it["name"])
		if nm == "" || seen[nm] {
			continue
		}
		seen[nm] = true
		items = append(items, it)
	}
	if len(items) == 0 {
		return empty
	}
	if len(items) > limit {
		items = items[:limit]
	}
	return map[string]any{"items": items, "ts": float64(now.Unix()), "sid": embyServerID()}
}

package catalog

import "time"

// Overview returns per-library totals and missing-poster/overview counts.
func (r *Reader) Overview() map[string]any {
	rows := QueryMaps(r.db, `select l.name, coalesce(s.total,0) as total, coalesce(s.no_poster,0) as np, coalesce(s.no_overview,0) as no
		from library l left join lib_stat s on s.library_id=l.id where l.enabled=1 order by l.id`)
	libsOut := []map[string]any{}
	var total, np, no int64
	for _, r := range rows {
		n := MapInt64Must(r, "total")
		libsOut = append(libsOut, map[string]any{
			"name": MapStr(r, "name"), "total": n,
			"no_poster": MapInt64Must(r, "np"), "no_overview": MapInt64Must(r, "no"),
		})
		total += n
		np += MapInt64Must(r, "np")
		no += MapInt64Must(r, "no")
	}
	return map[string]any{"total": total, "no_poster": np, "no_overview": no, "libs": libsOut, "ts": float64(time.Now().Unix())}
}

package catalog

import (
	"database/sql"
	"strings"
)

// LibRef is the catalog-side library row used by RBAC/admin handlers.
type LibRef struct {
	ID       int64
	PublicID string
	Name     string
	Source   string
	RootPath string
	Enabled  bool
	Items    int64
}

// LibraryRefs lists libraries from the catalog db. Returns nil when db is nil.
func LibraryRefs(db *sql.DB, withItems bool) []LibRef {
	if db == nil {
		return nil
	}
	q := `select l.id, coalesce(l.public_id,''), l.name, coalesce(l.source,''), coalesce(l.root_path,''), coalesce(l.enabled,1), 0 from library l order by l.id`
	if withItems {
		q = `select l.id, coalesce(l.public_id,''), l.name, coalesce(l.source,''), coalesce(l.root_path,''), coalesce(l.enabled,1),
			(select count(*) from item i where i.library_id=l.id and i.deleted_at=0) from library l order by l.id`
	}
	rows, err := db.Query(q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []LibRef
	for rows.Next() {
		var r LibRef
		var en int
		if rows.Scan(&r.ID, &r.PublicID, &r.Name, &r.Source, &r.RootPath, &en, &r.Items) == nil {
			r.Enabled = en != 0
			out = append(out, r)
		}
	}
	return out
}

// ItemRowsByIDs loads live catalog item rows (with lib and host_path) for the
// given ids in chunks. Missing/deleted items are simply absent.
func ItemRowsByIDs(db *sql.DB, ids []int64) map[int64]map[string]any {
	out := map[int64]map[string]any{}
	if len(ids) == 0 || db == nil {
		return out
	}
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		part := ids[start:end]
		ph := make([]string, len(part))
		args := make([]any, len(part))
		for i, id := range part {
			ph[i] = "?"
			args[i] = id
		}
		q := `select i.*, l.name as lib,
			(select count(*) from media_file mf2 where mf2.item_id=i.id and mf2.episode_no>0) as ec,
			(select mf.host_path from media_file mf where mf.item_id=i.id order by mf.is_primary desc, mf.id limit 1) as host_path
			from item i join library l on l.id=i.library_id
			where i.deleted_at=0 and l.enabled=1 and i.id in (` + strings.Join(ph, ",") + `)`
		for _, r := range QueryMaps(db, q, args...) {
			out[MapInt64Must(r, "id")] = r
		}
	}
	return out
}

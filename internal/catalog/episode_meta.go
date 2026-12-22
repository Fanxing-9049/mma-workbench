package catalog

import (
	"database/sql"

	"mma/internal/nfo"
)

// EpisodeMetaVersion bumps when media_file.ep_title/ep_plot backfill rules
// change. Backfill reads sibling "<stem>.nfo" files for episode rows once.
const EpisodeMetaVersion = "1"

func BackfillEpisodeMeta(db *sql.DB) error {
	if db == nil {
		return nil
	}
	var ver string
	_ = db.QueryRow("select v from meta where k='catalog_ep_meta_version'").Scan(&ver)
	if ver == EpisodeMetaVersion {
		return nil
	}
	if ok, err := TableHasColumn(db, "media_file", "host_path"); err != nil || !ok {
		return err
	}
	rows, err := db.Query(`select id, coalesce(host_path,'') from media_file
		where (coalesce(season_no,0)>0 or coalesce(episode_no,0)>0)`)
	if err != nil {
		return err
	}
	type epRow struct {
		id   int64
		host string
	}
	var list []epRow
	for rows.Next() {
		var r epRow
		if err := rows.Scan(&r.id, &r.host); err != nil {
			rows.Close()
			return err
		}
		if r.host != "" {
			list = append(list, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	upd, err := tx.Prepare("update media_file set ep_title=?, ep_plot=? where id=?")
	if err != nil {
		return err
	}
	for _, r := range list {
		title, plot := nfo.EpisodeMeta(r.host)
		if title == "" && plot == "" {
			continue
		}
		if _, err := upd.Exec(title, plot, r.id); err != nil {
			upd.Close()
			return err
		}
	}
	upd.Close()
	if _, err := tx.Exec("insert into meta(k,v) values('catalog_ep_meta_version',?) on conflict(k) do update set v=excluded.v", EpisodeMetaVersion); err != nil {
		return err
	}
	return tx.Commit()
}

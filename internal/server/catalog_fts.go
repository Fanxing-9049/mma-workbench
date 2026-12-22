package server

import (
	"log"
)

func (c *Catalog) ftsEnsure() {
	if c == nil || c.db == nil {
		return
	}
	need := c.meta("fts_version") != catalogFtsVersion
	if !need {
		var active, fts int64
		_ = c.db.QueryRow("select count(*) from item where deleted_at=0").Scan(&active)
		_ = c.db.QueryRow("select count(*) from item_fts").Scan(&fts)
		need = active != fts
	}
	if !need {
		return
	}
	c.ftsRebuildAll()
	c.setMeta("fts_version", catalogFtsVersion)
}

func (c *Catalog) ftsRebuildAll() {
	if c == nil || c.db == nil {
		return
	}
	c.wq.Lock()
	tx, err := c.db.Begin()
	if err == nil {
		_, _ = tx.Exec("delete from item_fts")
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) select id,coalesce(title,''),coalesce(num,'') from item where deleted_at=0")
		if e := tx.Commit(); e != nil {
			err = e
		}
	}
	c.wq.Unlock()
	if err != nil {
		log.Printf("[catalog] fts rebuild failed: %v", err)
	}
}

func (c *Catalog) ftsRebuildLibrary(libID int64) {
	if c == nil || c.db == nil || libID == 0 {
		return
	}
	c.wq.Lock()
	tx, err := c.db.Begin()
	if err == nil {
		_, _ = tx.Exec("delete from item_fts where rowid in (select id from item where library_id=?)", libID)
		_, _ = tx.Exec("insert into item_fts(rowid,title,num) select id,coalesce(title,''),coalesce(num,'') from item where deleted_at=0 and library_id=?", libID)
		if e := tx.Commit(); e != nil {
			err = e
		}
	}
	c.wq.Unlock()
	if err != nil {
		log.Printf("[catalog] fts rebuild lib %d failed: %v", libID, err)
	}
}

func (c *Catalog) cleanupDeletedMedia() {
	if c == nil || c.db == nil {
		return
	}
	c.wq.Lock()
	defer c.wq.Unlock()
	tx, err := c.db.Begin()
	if err != nil {
		return
	}
	del := func(q string, args ...any) int64 {
		r, e := tx.Exec(q, args...)
		if e != nil {
			return 0
		}
		n, _ := r.RowsAffected()
		return n
	}
	var n int64
	var hasDeletedMedia int
	_ = tx.QueryRow(`select exists(select 1 from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0) limit 1`).Scan(&hasDeletedMedia)
	var userFileIDs []int64
	if hasDeletedMedia == 1 {
		for _, r := range c.queryMaps(`select mf.id as id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0`) {
			userFileIDs = append(userFileIDs, mapInt64Must(r, "id"))
		}
		n += del(`delete from subtitle where media_file_id in (select mf.id from media_file mf join item i on i.id=mf.item_id where i.deleted_at>0)`)
		n += del(`delete from media_file where item_id in (select id from item where deleted_at>0)`)
	}
	var hasDeletedArtwork int
	_ = tx.QueryRow(`select exists(select 1 from item i join artwork a on a.item_id=i.id where i.deleted_at>0 limit 1)`).Scan(&hasDeletedArtwork)
	if hasDeletedArtwork == 1 {
		n += del(`delete from artwork where item_id in (select id from item where deleted_at>0)`)
	}
	orphan := func(table string) bool {
		var x int
		_ = tx.QueryRow("select exists(select 1 from " + table + " t where not exists(select 1 from media_file mf where mf.id=t.media_file_id)) limit 1").Scan(&x)
		return x == 1
	}
	if orphan("subtitle") {
		n += del(`delete from subtitle where not exists(select 1 from media_file mf where mf.id=subtitle.media_file_id)`)
	}
	if orphan("media_user") {
		n += del(`delete from media_user where not exists(select 1 from media_file mf where mf.id=media_user.media_file_id)`)
	}
	if orphan("play_progress") {
		n += del(`delete from play_progress where not exists(select 1 from media_file mf where mf.id=play_progress.media_file_id)`)
	}
	if orphan("play_history") {
		n += del(`delete from play_history where not exists(select 1 from media_file mf where mf.id=play_history.media_file_id)`)
	}
	if e := tx.Commit(); e != nil {
		log.Printf("[catalog] cleanup commit: %v", e)
		return
	}
	if c.s != nil && len(userFileIDs) > 0 {
		c.s.deleteUserDataForFiles(userFileIDs)
	}
	if n > 0 {
		log.Printf("[catalog] cleanup removed %d stale media/artwork rows", n)
	}
}

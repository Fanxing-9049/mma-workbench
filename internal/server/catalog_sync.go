package server

import (
	"log"
	"time"
)

func (c *Catalog) syncLibraries() error {
	if c == nil || c.db == nil {
		return nil
	}
	libs := c.s.getLibraries()
	c.wq.Lock()
	defer c.wq.Unlock()
	c.libIDMu.Lock()
	c.libIDs = map[string]int64{}
	c.libIDMu.Unlock()
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keep := map[string]bool{}
	now := time.Now().Unix()
	for _, l := range libs {
		keep[l.Name] = true
		root := c.s.resolveHostPath(l.Path)
		if _, err := tx.Exec(`insert into library(name,source,root_path,host_root,enabled,created_at,public_id)
			values(?,?,?,?,1,?,?)
			on conflict(name) do update set source=excluded.source,root_path=excluded.root_path,host_root=excluded.host_root,enabled=1`,
			l.Name, l.Source, l.Path, root, now, newOpaqueID()); err != nil {
			return err
		}
	}
	rows, err := tx.Query("select id, name, coalesce(enabled,1) from library")
	if err != nil {
		return err
	}
	type libRow struct {
		id      int64
		name    string
		enabled int
	}
	var existing []libRow
	for rows.Next() {
		var r libRow
		if rows.Scan(&r.id, &r.name, &r.enabled) == nil {
			existing = append(existing, r)
		}
	}
	rows.Close()
	removed := 0
	for _, lr := range existing {
		if keep[lr.name] {
			continue
		}
		// A disabled/removed library must release media_file.host_path rows,
		// otherwise a new library pointing at an overlapping path can never
		// index those files (host_path is globally unique).
		// Skip rows already soft-deleted and stripped by an earlier startup.
		// Re-processing all 160 historical rows on every boot only burns a
		// write transaction and spams the "cleaned" log.
		itemRows, e := tx.Query(`select id, deleted_at from item where library_id=? and (
			deleted_at=0
			or exists(select 1 from media_file mf where mf.item_id=item.id)
			or exists(select 1 from artwork a where a.item_id=item.id)
		)`, lr.id)
		if e != nil {
			return e
		}
		type itemRow struct {
			id        int64
			deletedAt int64
		}
		var items []itemRow
		for itemRows.Next() {
			var it itemRow
			if itemRows.Scan(&it.id, &it.deletedAt) == nil {
				items = append(items, it)
			}
		}
		itemRows.Close()
		for _, it := range items {
			c.deleteItemMediaFilesTx(tx, it.id)
			if _, e := tx.Exec("delete from artwork where item_id=?", it.id); e != nil {
				return e
			}
			if it.deletedAt == 0 {
				if _, e := tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, it.id); e != nil {
					return e
				}
				removed++
			}
			if _, e := tx.Exec("delete from item_fts where rowid=?", it.id); e != nil {
				return e
			}
		}
		if _, e := tx.Exec("delete from scan_dir where library_id=?", lr.id); e != nil {
			return e
		}
		if _, e := tx.Exec("update library set enabled=0 where id=?", lr.id); e != nil {
			return e
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.mdcLibMu.Lock()
	c.mdcLibCache = nil
	c.mdcLibMu.Unlock()
	if removed > 0 {
		c.invalidateItemsCache()
		log.Printf("[catalog] cleaned %d items from disabled libraries", removed)
	}
	return nil
}

func (c *Catalog) libraryID(name string) int64 {
	if c == nil || c.db == nil {
		return 0
	}
	c.libIDMu.Lock()
	if id, ok := c.libIDs[name]; ok {
		c.libIDMu.Unlock()
		return id
	}
	c.libIDMu.Unlock()
	var id int64
	_ = c.db.QueryRow("select id from library where name=?", name).Scan(&id)
	if id != 0 {
		c.libIDMu.Lock()
		c.libIDs[name] = id
		c.libIDMu.Unlock()
	}
	return id
}

func (c *Catalog) syncLibraryRow(l Library) int64 {
	id := c.libraryID(l.Name)
	if id == 0 {
		_ = c.syncLibraries()
		id = c.libraryID(l.Name)
	}
	return id
}

func (c *Catalog) recomputeStats() {
	if c == nil || c.db == nil {
		return
	}
	c.invalidateItemsCache()
	c.wq.Lock()
	defer c.wq.Unlock()
	now := time.Now().Unix()
	_, _ = c.db.Exec("delete from lib_stat")
	_, _ = c.db.Exec(`insert into lib_stat(library_id,total,no_poster,no_overview,updated_at)
		select library_id, count(*),
			sum(case when has_poster=0 then 1 else 0 end),
			sum(case when has_overview=0 then 1 else 0 end), ?
		from item where deleted_at=0 group by library_id`, now)
}

func (c *Catalog) updateLibStat(libID int64) {
	if c == nil || c.db == nil || libID == 0 {
		return
	}
	c.wq.Lock()
	if _, err := c.db.Exec(`insert into lib_stat(library_id,total,no_poster,no_overview,updated_at)
		select ?, count(*), sum(case when has_poster=0 then 1 else 0 end),
			sum(case when has_overview=0 then 1 else 0 end), ?
		from item where deleted_at=0 and library_id=?
		on conflict(library_id) do update set total=excluded.total,no_poster=excluded.no_poster,no_overview=excluded.no_overview,updated_at=excluded.updated_at`,
		libID, time.Now().Unix(), libID); err != nil {
		log.Printf("[catalog] updateLibStat %d: %v", libID, err)
	}
	c.wq.Unlock()
	// Clear again after the stat row lands: a concurrent list request between
	// the item upsert and this update may have cached the old total.
	c.invalidateItemsCache()
}

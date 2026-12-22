package server

import (
	"database/sql"
	"log"
	"path/filepath"
	"strings"
	"time"
)

func (c *Catalog) reconcileMissing(libID int64, seen map[string]bool) int {
	if c == nil || c.db == nil || libID <= 0 {
		return 0
	}
	rows := c.queryMaps("select id,rel_dir,public_id,title,num from item where library_id=? and deleted_at=0", libID)
	type staleItem struct {
		id              int64
		pub, title, num string
	}
	var stale []staleItem
	for _, r := range rows {
		rel := mapStr(r, "rel_dir")
		if !seen[rel] {
			stale = append(stale, staleItem{id: mapInt64Must(r, "id"), pub: mapStr(r, "public_id"), title: mapStr(r, "title"), num: mapStr(r, "num")})
		}
	}
	if len(stale) == 0 {
		return 0
	}
	now := time.Now().Unix()
	c.wq.Lock()
	tx, err := c.db.Begin()
	if err != nil {
		c.wq.Unlock()
		return 0
	}
	var userFileIDs []int64
	for _, it := range stale {
		userFileIDs = append(userFileIDs, c.deleteItemMediaFilesTx(tx, it.id)...)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, it.id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", it.id)
	}
	if e := tx.Commit(); e != nil {
		log.Printf("[catalog] reconcile commit library %d: %v", libID, e)
		c.wq.Unlock()
		return 0
	}
	c.wq.Unlock()
	if c.s != nil && len(userFileIDs) > 0 {
		c.s.deleteUserDataForFiles(userFileIDs)
	}
	c.invalidateItemsCache()
	for _, it := range stale {
		c.s.sseBroadcast("item", map[string]any{"action": "removed", "id": it.pub, "name": it.title, "num": it.num, "ts": now})
		c.s.emit("info", "item", "item.removed", "条目已移除: "+it.title, map[string]any{"public_id": it.pub, "num": it.num})
	}
	log.Printf("[catalog] reconciled %d missing items in library %d", len(stale), libID)
	return len(stale)
}

func (c *Catalog) reconcileMissingPrefix(libID int64, relPrefix string, seen map[string]bool) int {
	if c == nil || c.db == nil || libID <= 0 {
		return 0
	}
	rows := c.queryMaps("select id,rel_dir,public_id,title,num from item where library_id=? and deleted_at=0 and (rel_dir=? or rel_dir like ?)", libID, relPrefix, relPrefix+"/%")
	type staleItem struct {
		id              int64
		pub, title, num string
	}
	var stale []staleItem
	for _, r := range rows {
		rel := mapStr(r, "rel_dir")
		if !seen[rel] {
			stale = append(stale, staleItem{id: mapInt64Must(r, "id"), pub: mapStr(r, "public_id"), title: mapStr(r, "title"), num: mapStr(r, "num")})
		}
	}
	if len(stale) == 0 {
		return 0
	}
	now := time.Now().Unix()
	c.wq.Lock()
	tx, err := c.db.Begin()
	if err != nil {
		c.wq.Unlock()
		return 0
	}
	var userFileIDs []int64
	for _, it := range stale {
		userFileIDs = append(userFileIDs, c.deleteItemMediaFilesTx(tx, it.id)...)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, it.id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", it.id)
	}
	if e := tx.Commit(); e != nil {
		c.wq.Unlock()
		return 0
	}
	c.wq.Unlock()
	if c.s != nil && len(userFileIDs) > 0 {
		c.s.deleteUserDataForFiles(userFileIDs)
	}
	c.invalidateItemsCache()
	for _, it := range stale {
		c.s.sseBroadcast("item", map[string]any{"action": "removed", "id": it.pub, "name": it.title, "num": it.num, "ts": now})
		c.s.emit("info", "item", "item.removed", "条目已移除: "+it.title, map[string]any{"public_id": it.pub, "num": it.num})
	}
	return len(stale)
}

func (c *Catalog) softDeleteFolder(lib Library, libID int64, root, folder string) {
	rel, err := filepath.Rel(root, folder)
	if err != nil || strings.HasPrefix(rel, "..") {
		return
	}
	rel = filepath.ToSlash(rel)
	if rel == "" || rel == "." {
		return
	}
	rows := c.queryMaps("select id,public_id,title,num from item where library_id=? and deleted_at=0 and (rel_dir=? or rel_dir like ?)", libID, rel, rel+"/%")
	if len(rows) == 0 {
		return
	}
	now := time.Now().Unix()
	c.wq.Lock()
	tx, err := c.db.Begin()
	if err != nil {
		c.wq.Unlock()
		return
	}
	for _, r := range rows {
		id := mapInt64Must(r, "id")
		c.deleteItemMediaFilesTx(tx, id)
		_, _ = tx.Exec("update item set deleted_at=? where id=? and deleted_at=0", now, id)
		_, _ = tx.Exec("delete from item_fts where rowid=?", id)
	}
	if e := tx.Commit(); e != nil {
		c.wq.Unlock()
		return
	}
	c.wq.Unlock()
	c.invalidateItemsCache()
	for _, r := range rows {
		c.s.sseBroadcast("item", map[string]any{
			"action": "removed", "id": mapStr(r, "public_id"), "lib": lib.Name,
			"num": mapStr(r, "num"), "name": mapStr(r, "title"), "ts": now,
		})
		c.s.emit("info", "item", "item.removed", "条目已移除: "+mapStr(r, "title"), map[string]any{"public_id": mapStr(r, "public_id"), "lib": lib.Name, "num": mapStr(r, "num")})
	}
}

// deleteItemMediaFilesTx removes media_file rows for an item and returns the
// removed file ids so the caller can purge user data from the state db after
// the catalog transaction commits.
func (c *Catalog) deleteItemMediaFilesTx(tx *sql.Tx, itemID int64) []int64 {
	var ids []int64
	if rows, err := tx.Query("select id from media_file where item_id=?", itemID); err == nil {
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			_, _ = tx.Exec("delete from subtitle where media_file_id=?", id)
		}
	}
	_, _ = tx.Exec("delete from media_file where item_id=?", itemID)
	return ids
}

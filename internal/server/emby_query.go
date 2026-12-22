package server

import (
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) embyQueryRows(r *http.Request, libName, term, only, order string) []map[string]any {
	return s.embyQueryRowsN(r, libName, term, only, order, 0)
}

// embyQueryRowsN is embyQueryRows with an optional SQL LIMIT (0 = unlimited).

func (s *Server) embyQueryRowsN(r *http.Request, libName, term, only, order string, sqlLimit int) []map[string]any {
	c := s.catUsable()
	if c == nil || c.db == nil {
		return nil
	}
	cacheKey := fmt.Sprintf("%s|%s|%s|%s|%s|%d", s.reqUserKey(r), libName, term, only, order, sqlLimit)
	for {
		if rows, ok := s.embyCache.Get(cacheKey); ok {
			return rows
		}
		// Single-flight: if another request is already running this exact
		// query, wait for it instead of launching a duplicate full scan.
		if ch, ok := s.embyCache.WaitInflight(cacheKey); ok {
			<-ch
			continue
		}
		done := s.embyCache.StartInflight(cacheKey)
		defer s.embyCache.EndInflight(cacheKey, done)
		break
	}
	where := []string{"i.deleted_at=0", "l.enabled=1"}
	args := []any{}
	if libName != "" {
		where = append(where, "l.name=?")
		args = append(args, libName)
	}
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(i.title like ? or i.num like ? or i.series_key like ? or i.rel_dir like ?)")
		args = append(args, like, like, like, like)
	}
	if only == "movie" {
		where = append(where, "coalesce(m.ec,0)=0")
	} else if only == "series" {
		where = append(where, "coalesce(m.ec,0)>0")
	}
	if order == "" {
		order = "i.sort_title, i.id"
	}
	// Whitelist ORDER BY: the clause is concatenated into SQL.
	switch order {
	case "i.sort_title, i.id", "i.date_created desc, i.id desc":
	default:
		order = "i.sort_title, i.id"
	}
	q := `select i.id,i.public_id,i.title,i.sort_title,i.num,i.year,i.premiere_date,i.overview,i.genres,i.has_poster,i.poster_ver,i.rel_dir,i.series_key,i.season_no,i.nfo_mtime,
		l.name as lib, l.public_id as lib_pid, coalesce(m.mc,0) as mc, coalesce(m.ec,0) as ec
		from item i join library l on l.id=i.library_id
		left join (select item_id,count(*) as mc,sum(case when episode_no>0 then 1 else 0 end) as ec from media_file group by item_id) m on m.item_id=i.id
		where ` + strings.Join(where, " and ") + ` order by ` + order
	if sqlLimit > 0 {
		q += " limit ?"
		args = append(args, sqlLimit)
	}
	rows := c.queryMaps(q, args...)
	s.embyCache.Put(cacheKey, rows)
	return rows
}

func (s *Server) embyRowByPublic(pub string) map[string]any {
	c := s.catUsable()
	if c == nil || pub == "" {
		return nil
	}
	rows := c.queryMaps(`select i.*, l.name as lib, l.public_id as lib_pid,
		(select count(*) from media_file mf where mf.item_id=i.id) as mc,
		(select coalesce(sum(case when mf.episode_no>0 then 1 else 0 end),0) from media_file mf where mf.item_id=i.id) as ec
		from item i join library l on l.id=i.library_id where i.public_id=? and i.deleted_at=0 limit 1`, pub)
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

func (s *Server) embySeriesRows(r *http.Request, lib, key string) []map[string]any {
	c := s.catUsable()
	if c == nil || key == "" {
		return nil
	}
	where := []string{"i.deleted_at=0", "l.enabled=1", "i.series_key=?", "l.name=?"}
	args := []any{key, lib}
	where, args = appendAllowedLibFilter(where, args, "l.name", s.allowedLibraries(r))
	rows := c.queryMaps(`select i.*, l.name as lib, l.public_id as lib_pid,
		(select count(*) from media_file mf where mf.item_id=i.id) as mc,
		(select coalesce(sum(case when mf.episode_no>0 then 1 else 0 end),0) from media_file mf where mf.item_id=i.id) as ec
		from item i join library l on l.id=i.library_id where `+strings.Join(where, " and ")+` order by i.season_no, i.id`, args...)
	return rows
}

package server

import (
	"fmt"
	"mma/internal/store"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func (s *Server) taskWhere(q url.Values) (string, []any) {
	st := q.Get("status")
	if st == "" {
		st = "all"
	}
	if _, ok := statusGroups[st]; !ok && st != "all" {
		st = "all"
	}
	f := q.Get("filter")
	if f == "" {
		f = "all"
	}
	if _, ok := taskFilters[f]; !ok {
		f = "all"
	}
	where := []string{taskFilters[f]}
	args := []any{}
	if grp := statusGroups[st]; grp != nil {
		ph := make([]string, len(grp))
		for i, v := range grp {
			ph[i] = "?"
			args = append(args, v)
		}
		where = append(where, "status in ("+strings.Join(ph, ",")+")")
	}
	if term := strings.TrimSpace(q.Get("q")); term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(number like ? or title like ? or actors like ? or target_path like ? or source_path like ?)")
		for i := 0; i < 5; i++ {
			args = append(args, like)
		}
	}
	return strings.Join(where, " and "), args
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := store.ParseClampedInt(q.Get("page"), 1, 1, 100000)
	size := store.ParseClampedInt(q.Get("size"), 30, 1, 60)
	where, args := s.taskWhere(q)
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var total int64
	db.QueryRow("select count(*) from task where "+where, args...).Scan(&total)
	rows, err := queryMaps(db, "select "+taskCols+" from task where "+where+" order by id desc limit ? offset ?",
		append(args, size, (page-1)*size)...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		items = append(items, s.rowToItem(r))
	}
	writeJSON(w, 200, map[string]any{"total": total, "page": page, "size": size, "items": items})
}

func (s *Server) handleIDs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := store.ParseClampedInt(q.Get("limit"), 200, 1, 200)
	where, args := s.taskWhere(q)
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var total int64
	db.QueryRow("select count(*) from task where "+where, args...).Scan(&total)
	ids := []int64{}
	if rows, err := db.Query("select id from task where "+where+" order by id desc limit ?", append(args, limit)...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
	}
	writeJSON(w, 200, map[string]any{"total": total, "ids": ids})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	st := s.getStats()
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rows, err := queryMaps(db, "select "+taskCols+" from task order by id desc limit 10")
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	recent := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		recent = append(recent, s.rowToItem(x))
	}
	writeJSON(w, 200, map[string]any{"stats": st, "disks": s.disksInfo(), "recent": recent})
}

func (s *Server) handleActresses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	term := strings.TrimSpace(q.Get("q"))
	page := store.ParseClampedInt(q.Get("page"), 1, 1, 100000)
	size := store.ParseClampedInt(q.Get("size"), 48, 1, 96)
	where := []string{"visibility = 'active'"}
	args := []any{}
	if term != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(term) + "%"
		where = append(where, "(canonical_name like ? or aliases like ?)")
		args = append(args, like, like)
	}
	w0 := strings.Join(where, " and ")
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var total int64
	db.QueryRow("select count(*) from actress_profile where "+w0, args...).Scan(&total)
	rows, err := queryMaps(db, "select id, canonical_name, work_count, avatar_path from actress_profile where "+w0+
		" order by work_count desc, id asc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		av := ""
		if mapStr(x, "avatar_path") != "" {
			av = fmt.Sprintf("/api/avatar?id=%d", numInt64(x["id"]))
		}
		items = append(items, map[string]any{
			"id": x["id"], "name": x["canonical_name"], "work_count": x["work_count"], "avatar": av,
		})
	}
	writeJSON(w, 200, map[string]any{"total": total, "page": page, "size": size, "items": items})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lvl := q.Get("level")
	if lvl == "" {
		lvl = "all"
	}
	tid := strings.TrimSpace(q.Get("task_id"))
	page := store.ParseClampedInt(q.Get("page"), 1, 1, 100000)
	size := store.ParseClampedInt(q.Get("size"), 50, 1, 200)
	where := []string{"1=1"}
	args := []any{}
	if lvl == "Error" || lvl == "Warn" || lvl == "Info" {
		where = append(where, "level = ?")
		args = append(args, lvl)
	}
	if tid != "" {
		if n, err := strconv.ParseInt(tid, 10, 64); err == nil {
			where = append(where, "task_id = ?")
			args = append(args, n)
		}
	}
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	rows, err := queryMaps(db, "select id, task_id, stage, level, message from log where "+
		strings.Join(where, " and ")+" order by id desc limit ? offset ?", append(args, size, (page-1)*size)...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, x := range rows {
		items = append(items, map[string]any{
			"id": x["id"], "task_id": x["task_id"], "stage": x["stage"], "level": x["level"], "message": x["message"],
		})
	}
	writeJSON(w, 200, map[string]any{"items": items, "page": page, "size": size, "has_more": len(items) == size})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	privileged := true
	if u := currentAuthUser(r); u != nil && !u.Can(permMetadataEdit) {
		privileged = false
	}
	if !s.mdcEnabled() {
		out := map[string]any{
			"config": map[string]any{}, "disks": s.disksInfo(), "db": nil,
			"path_map": s.pathMapJSON(), "mdc": false,
		}
		if !privileged {
			out = map[string]any{"config": map[string]any{}, "disks": s.disksInfoPublic(), "db": nil, "path_map": []any{}, "mdc": false}
		}
		writeJSON(w, 200, out)
		return
	}
	if !privileged {
		writeJSON(w, 200, map[string]any{
			"config": map[string]any{}, "disks": s.disksInfoPublic(), "db": nil,
			"path_map": []any{}, "mdc": true,
		})
		return
	}
	db, err := s.mdcDB()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	counts := map[string]int64{}
	for _, t := range []string{"task", "log", "actress_profile", "manual_job", "wash_record"} {
		var n int64
		if err := db.QueryRow("select count(*) from " + t).Scan(&n); err == nil {
			counts[t] = n
		}
	}
	var size int64
	for _, suf := range []string{"", "-wal", "-shm"} {
		if st, err := os.Stat(s.cfgSnap().MdcDB + suf); err == nil {
			size += st.Size()
		}
	}
	writeJSON(w, 200, map[string]any{
		"config": s.loadMdcConfigSanitized(), "disks": s.disksInfo(),
		"db": map[string]any{"size": size, "counts": counts}, "path_map": s.pathMapJSON(),
	})
}

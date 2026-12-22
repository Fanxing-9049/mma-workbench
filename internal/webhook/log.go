package webhook

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"mma/internal/catalog"
	"mma/internal/store"
)

// LogFilter holds the query-string filters for the webhook delivery log.
type LogFilter struct {
	Level    string
	Category string
	Action   string
	Ok       string
	Q        string
	Since    int64
	Until    int64
}

// LikeEscape escapes LIKE wildcards so user search text matches literally.
func LikeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.ToLower(s)) + "%"
}

// Where builds the SQL condition and args for f.
func (f LogFilter) Where() (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if v := strings.ToLower(strings.TrimSpace(f.Level)); v != "" {
		where = append(where, "lower(level) = ?")
		args = append(args, v)
	}
	if v := strings.ToLower(strings.TrimSpace(f.Category)); v != "" {
		where = append(where, "lower(category) like ? escape '\\'")
		args = append(args, strings.ToLower(v)+"%")
	}
	if v := strings.ToLower(strings.TrimSpace(f.Action)); v != "" {
		where = append(where, "lower(action) like ? escape '\\'")
		args = append(args, strings.ToLower(v)+"%")
	}
	if v := strings.TrimSpace(f.Ok); v != "" {
		if v == "1" || strings.EqualFold(v, "true") {
			where = append(where, "ok = 1")
		} else if v == "0" || strings.EqualFold(v, "false") {
			where = append(where, "ok = 0")
		}
	}
	if v := strings.TrimSpace(f.Q); v != "" {
		pat := LikeEscape(v)
		where = append(where, `(lower(message) like ? escape '\' or lower(endpoint) like ? escape '\' or lower(url) like ? escape '\' or lower(action) like ? escape '\' or lower(error) like ? escape '\')`)
		args = append(args, pat, pat, pat, pat, pat)
	}
	if f.Since > 0 {
		where = append(where, "ts >= ?")
		args = append(args, f.Since)
	}
	if f.Until > 0 {
		where = append(where, "ts <= ?")
		args = append(args, f.Until)
	}
	return strings.Join(where, " and "), args
}

const logColumns = "id,ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms"

// LogList returns one page of delivery rows plus the total count.
func LogList(db *sql.DB, f LogFilter, limit, offset int) ([]map[string]any, int) {
	rows := []map[string]any{}
	if db == nil {
		return rows, 0
	}
	cond, args := f.Where()
	var total int
	_ = db.QueryRow(`select count(*) from webhook_delivery where `+cond, args...).Scan(&total)
	listArgs := append(append([]any{}, args...), limit, offset)
	rows = catalog.QueryMaps(db, `select `+logColumns+` from webhook_delivery where `+cond+` order by id desc limit ? offset ?`, listArgs...)
	if rows == nil {
		rows = []map[string]any{}
	}
	return rows, total
}

// LogExport returns up to max matching rows for CSV export.
func LogExport(db *sql.DB, f LogFilter, max int) ([]map[string]any, error) {
	if db == nil {
		return nil, sql.ErrConnDone
	}
	cond, args := f.Where()
	allArgs := append(append([]any{}, args...), max)
	rows, err := catalog.QueryMapsErr(db, `select `+logColumns+` from webhook_delivery where `+cond+` order by id desc limit ?`, allArgs...)
	return rows, err
}

// MergeSecrets fills empty secrets in incoming endpoints from the previously
// stored ones (matched by URL) so the UI never has to echo secrets.
func MergeSecrets(incoming, old []Endpoint) []Endpoint {
	oldByURL := map[string]string{}
	for _, ep := range old {
		if ep.URL != "" && ep.Secret != "" {
			oldByURL[ep.URL] = ep.Secret
		}
	}
	for i := range incoming {
		if incoming[i].Secret == "" {
			if sec, ok := oldByURL[incoming[i].URL]; ok {
				incoming[i].Secret = sec
			}
		}
	}
	return incoming
}

// RetryOne re-delivers one recorded delivery row. Returns a result map with
// ok/status/error/duration_ms/event_id, or not_found/error on failure.
func (s *Service) RetryOne(db *sql.DB, id int64) map[string]any {
	if db == nil {
		return map[string]any{"id": id, "ok": false, "not_found": true, "error": "投递记录不存在"}
	}
	rows := catalog.QueryMaps(db, `select id,event_id,action,level,category,message,endpoint,url,payload from webhook_delivery where id = ?`, id)
	if len(rows) == 0 {
		return map[string]any{"id": id, "ok": false, "not_found": true, "error": "投递记录不存在"}
	}
	row := rows[0]
	rowURL := store.PyStr(row["url"])
	var eps []Endpoint
	if s.deps.Config != nil {
		_, _, eps = s.deps.Config()
	}
	var ep *Endpoint
	for i := range eps {
		if eps[i].URL == rowURL {
			ep = &eps[i]
			break
		}
	}
	if ep == nil {
		return map[string]any{"id": id, "ok": false, "error": "端点已不在配置中: " + rowURL}
	}
	var ev Event
	if p := store.PyStr(row["payload"]); p != "" {
		_ = json.Unmarshal([]byte(p), &ev)
	}
	if ev.Action == "" {
		ev.Action = store.PyStr(row["action"])
		ev.Level = store.PyStr(row["level"])
		ev.Category = store.PyStr(row["category"])
		ev.Message = store.PyStr(row["message"])
	}
	ev.ID = NewEventID()
	ev.TS = time.Now().Unix()
	ev.Server = "MMA"
	payload, err := json.Marshal(ev)
	if err != nil {
		return map[string]any{"id": id, "ok": false, "error": err.Error()}
	}
	ok, status, errText, durMs := s.Post(*ep, ev, payload)
	s.record(ev, ep.Name, ep.URL, ok, status, errText, 1, durMs)
	return map[string]any{"id": id, "ok": ok, "status": status, "error": errText, "duration_ms": durMs, "event_id": ev.ID}
}

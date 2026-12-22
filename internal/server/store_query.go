package server

import (
	"database/sql"
	"encoding/json"
	"math"
	"mma/internal/store"
	"path/filepath"
	"strconv"
	"strings"
)

func queryMaps(db *sql.DB, q string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			switch v := vals[i].(type) {
			case []byte:
				m[c] = string(v)
			default:
				m[c] = v
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func jsonObj(s string) map[string]any {
	if s == "" {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// pyDirname / pyBasename mirror os.path.dirname / os.path.basename ("" stays "").
func pyDirname(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Dir(p)
}

func pyBasename(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

func orEmpty(v any) string {
	if !pyTruthy(v) {
		return ""
	}
	return store.PyStr(v)
}

func boolOf(v any) bool { return pyTruthy(v) }

// rowToItem converts a task row to the JSON item shape consumed by mma.html.
func (s *Server) rowToItem(r map[string]any) map[string]any {
	get := func(k string) string { return mapStr(r, k) }
	ir := jsonObj(get("image_result"))
	pr := jsonObj(get("parse_result"))
	md := jsonObj(get("metadata"))
	em := store.AsMap(pr["extra_meta"])
	if em == nil {
		em = map[string]any{}
	}
	target := get("target_path")
	if target == "" {
		target = get("source_path")
	}
	started := get("started_at")
	if started == "" {
		started = get("created_at")
	}
	var duration any
	if a, ok := store.ParseISOTime(started); ok {
		if b, ok2 := store.ParseISOTime(get("end_at")); ok2 {
			d := math.Round(b.Sub(a).Seconds()*100) / 100
			duration = d
		}
	}
	poster := orEmpty(ir["poster"])
	scrape := get("target_path")
	if scrape == "" {
		scrape = get("target_dir")
	}
	statusVal := r["status"]
	statusTextVal := ""
	statusNum := -9999
	if n, ok := mapInt64(r, "status"); ok {
		statusNum = int(n)
		if t, ok := statusText[statusNum]; ok {
			statusTextVal = t
		} else {
			statusTextVal = strconv.Itoa(statusNum)
		}
	} else {
		statusTextVal = "None"
	}
	trigNum, _ := mapInt64(r, "trigger")
	trigTxt, ok := triggerText[int(trigNum)]
	if !ok {
		trigTxt = mapStr(r, "trigger")
	}
	linkNum, _ := mapInt64(r, "link_mode")
	linkTxt, ok := linkText[int(linkNum)]
	if !ok {
		linkTxt = mapStr(r, "link_mode")
	}
	var titleVal any = r["title"]
	if !pyTruthy(titleVal) {
		titleVal = md["Title"]
	}
	if titleVal == nil {
		titleVal = ""
	}
	var seriesVal any = md["Series"]
	if seriesVal == nil {
		seriesVal = ""
	}
	part := em["part"]
	if part == nil {
		part = ""
	}
	b := func(k string) bool { v, _ := em[k].(bool); return v }
	res := strings.TrimLeft(orEmpty(em["resolution"]), "_")
	return map[string]any{
		"id":         r["id"],
		"number":     get("number"),
		"title":      titleVal,
		"actors":     get("actors"),
		"series":     seriesVal,
		"poster":     poster,
		"dir":        store.SlashDir(target),
		"file":       store.SlashBase(target),
		"watch_dir":  store.SlashDir(get("source_path")),
		"scrape_dir": store.SlashDir(scrape),
		"strm_dir":   store.SlashDir(poster),
		"version": map[string]any{
			"resolution": res,
			"uncensored": b("is_uncensored"),
			"leak":       b("is_uncensored_leak"),
			"hack":       b("is_uncensored_hack"),
			"censored":   b("is_censored"),
			"ltx":        b("is_ltx"),
			"subtitle":   b("has_subtitle"),
			"part":       part,
		},
		"status":       statusVal,
		"status_text":  statusTextVal,
		"trigger_text": trigTxt,
		"link_text":    linkTxt,
		"subtitle":     b("has_subtitle"),
		"ltx":          b("is_ltx"),
		"category":     catText(pr["category"]),
		"error":        get("error_message"),
		"duration":     duration,
		"created_at":   get("created_at"),
		"started_at":   get("started_at"),
		"end_at":       get("end_at"),
	}
}

func catText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		for k, vv := range t {
			if sub, ok := vv.(map[string]any); ok {
				if s := catText(sub); s != "" {
					return k + "/" + s
				}
				return k
			}
			if vv != nil {
				return store.PyStr(vv)
			}
			return k
		}
	}
	return ""
}

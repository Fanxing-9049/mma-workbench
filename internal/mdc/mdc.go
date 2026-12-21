// Package mdc holds pure MDC (mdc_ng) helpers: library eligibility, task index
// building from mdc_ng.db and item state decoration.
package mdc

import (
	"database/sql"
	"strings"
)

// ItemInfo is one MDC task row projected onto a catalog item.
type ItemInfo struct {
	ID     int64
	Status int
	Stage  int
	Number string
	ErrMsg string
}

// ItemIndex maps catalog rel_dir ("lib/rel") and normalized number to tasks.
type ItemIndex struct {
	Rel map[string]ItemInfo
	Num map[string]ItemInfo
}

// EmptyItemIndex returns an initialized empty index.
func EmptyItemIndex() *ItemIndex {
	return &ItemIndex{Rel: map[string]ItemInfo{}, Num: map[string]ItemInfo{}}
}

// EligibleLibrary returns true only for the three library families that
// participate in MDC: JAV (R+18/JAV), 洋马 (大洋马) and 黄果短剧.
func EligibleLibrary(name, rootPath string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	p := strings.ToLower(strings.ReplaceAll(rootPath, "\\", "/"))
	if strings.Contains(p, "/r+18/jav") || strings.Contains(p, "/jav/") || strings.HasPrefix(p, "/jav") {
		return true
	}
	if strings.Contains(p, "大洋马") || strings.Contains(n, "洋马") {
		return true
	}
	if strings.Contains(p, "黄果") || strings.Contains(n, "黄果") {
		return true
	}
	return false
}

// RelFromTarget derives the catalog rel_dir from an MDC target_path.
func RelFromTarget(tp string) string {
	tp = strings.TrimSpace(tp)
	if tp == "" {
		return ""
	}
	for _, mark := range []string{"/待整理/刮削中/刮削目录/", "/R+18/JAV/"} {
		i := strings.Index(tp, mark)
		if i < 0 {
			continue
		}
		rest := strings.Trim(tp[i+len(mark):], "/")
		if rest == "" {
			return ""
		}
		if j := strings.LastIndex(rest, "/"); j > 0 {
			return rest[:j]
		}
		return ""
	}
	return ""
}

// BuildItemIndex reads the mdc_ng.db task table into an index (highest id wins).
func BuildItemIndex(db *sql.DB) *ItemIndex {
	idx := EmptyItemIndex()
	if db == nil {
		return idx
	}
	rows, err := db.Query("select id, status, stage, coalesce(error_message,''), coalesce(target_path,''), coalesce(number,''), coalesce(normalized_number,'') from task")
	if err != nil {
		return idx
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var status, stage int
		var errMsg, tp, number, nn string
		if rows.Scan(&id, &status, &stage, &errMsg, &tp, &number, &nn) != nil {
			continue
		}
		info := ItemInfo{ID: id, Status: status, Stage: stage, Number: strings.TrimSpace(number), ErrMsg: errMsg}
		if info.Number == "" {
			info.Number = strings.TrimSpace(nn)
		}
		if rel := RelFromTarget(tp); rel != "" {
			if cur, ok := idx.Rel[rel]; !ok || id > cur.ID {
				idx.Rel[rel] = info
			}
		}
		key := strings.ToUpper(strings.TrimSpace(nn))
		if key == "" {
			key = strings.ToUpper(strings.TrimSpace(number))
		}
		if key != "" {
			if cur, ok := idx.Num[key]; !ok || id > cur.ID {
				idx.Num[key] = info
			}
		}
	}
	return idx
}

// ApplyState writes the mdc_* fields onto an API item map.
func ApplyState(out map[string]any, eligible bool, info ItemInfo, linked bool) {
	if !eligible {
		out["mdc_lib"] = false
		out["mdc_state"] = "non_mdc"
		out["mdc_id"] = nil
		out["mdc_number"] = ""
		out["mdc_status"] = nil
		out["mdc_stage"] = nil
		out["mdc_error"] = ""
		return
	}
	out["mdc_lib"] = true
	if !linked {
		out["mdc_state"] = "unlinked"
		out["mdc_id"] = nil
		out["mdc_number"] = ""
		out["mdc_status"] = nil
		out["mdc_stage"] = nil
		out["mdc_error"] = ""
		return
	}
	out["mdc_state"] = "linked"
	out["mdc_id"] = info.ID
	out["mdc_number"] = info.Number
	out["mdc_status"] = info.Status
	out["mdc_stage"] = info.Stage
	out["mdc_error"] = info.ErrMsg
}

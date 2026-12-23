package catalog

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"mma/internal/mdc"
)

// 查缺补漏工作台：只读 catalog 索引库 + 只读 mdc_ng.db 任务索引。
const (
	GapJavCond    = "((l.root_path like '%/R+18/JAV/%' or l.root_path like '%/R+18/JAV' or l.root_path like '%/大洋马%' or l.root_path like '%/洋马%' or l.name like '%洋马%' or l.root_path like '%/黄果%' or l.name like '%黄果%') and l.name not in (select name from western_lib))"
	GapRelExpr    = "(case when instr(i.rel_dir,'#')>0 then substr(i.rel_dir,1,instr(i.rel_dir,'#')-1) else i.rel_dir end)"
	GapLinkedCond = "(exists(select 1 from mdc_rel r where r.rel=l.name||'/'||" + GapRelExpr + ") or (i.num!='' and exists(select 1 from mdc_num n where n.num=upper(trim(i.num)))))"
	GapFailedCond = "(exists(select 1 from mdc_rel r where r.rel=l.name||'/'||" + GapRelExpr + " and r.status in (-1,-2)) or (i.num!='' and exists(select 1 from mdc_num n where n.num=upper(trim(i.num)) and n.status in (-1,-2))))"
)

func GapInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		var n int64
		fmt.Sscanf(x, "%d", &n)
		return n
	}
	return 0
}

func GapStr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

type GapTaskInfo struct {
	ID     int64
	Status int
	ErrMsg string
}

type GapMdcIndex struct {
	Rel         map[string]GapTaskInfo
	Num         map[string]GapTaskInfo
	FailedTasks int64
}

// BuildGapIndex reads MDC task rows and indexes them by rel_dir / normalized number.
func BuildGapIndex(db *sql.DB) *GapMdcIndex {
	idx := &GapMdcIndex{Rel: map[string]GapTaskInfo{}, Num: map[string]GapTaskInfo{}}
	if db == nil {
		return idx
	}
	non2 := map[int64]GapTaskInfo{}
	rows := QueryMaps(db, "select id,status,error_message from task where status < 2 or status > 2")
	if rows != nil {
		for _, r := range rows {
			st := int(GapInt(r["status"]))
			info := GapTaskInfo{Status: st, ErrMsg: GapStr(r["error_message"])}
			non2[GapInt(r["id"])] = info
			if st == -1 || st == -2 {
				idx.FailedTasks++
			}
		}
	} else {
		log.Printf("[gaps] mdc non2 query failed")
		return idx
	}
	rows = QueryMaps(db, "select id,target_path from task where target_path is not null and target_path != ''")
	if rows != nil {
		for _, r := range rows {
			id := GapInt(r["id"])
			rel := mdc.RelFromTarget(GapStr(r["target_path"]))
			if rel == "" {
				continue
			}
			if cur, ok := idx.Rel[rel]; !ok || id > cur.ID {
				info := GapTaskInfo{ID: id, Status: 2}
				if x, ok := non2[id]; ok {
					info.Status, info.ErrMsg = x.Status, x.ErrMsg
				}
				idx.Rel[rel] = info
			}
		}
	} else {
		log.Printf("[gaps] mdc rel query failed")
	}
	rows = QueryMaps(db, "select id,normalized_number from task where normalized_number is not null")
	if rows != nil {
		for _, r := range rows {
			id := GapInt(r["id"])
			nn := strings.ToUpper(strings.TrimSpace(GapStr(r["normalized_number"])))
			if nn == "" {
				continue
			}
			if cur, ok := idx.Num[nn]; !ok || id > cur.ID {
				info := GapTaskInfo{ID: id, Status: 2}
				if x, ok := non2[id]; ok {
					info.Status, info.ErrMsg = x.Status, x.ErrMsg
				}
				idx.Num[nn] = info
			}
		}
	} else {
		log.Printf("[gaps] mdc num query failed")
	}
	return idx
}

// ItemFolderRel strips the "#..." suffix used by catalog rel_dir values.
func ItemFolderRel(rel string) string {
	if i := strings.Index(rel, "#"); i >= 0 {
		return rel[:i]
	}
	return rel
}

// ComputeGapStats computes the gap-workbench counters from the catalog db.
func ComputeGapStats(db *sql.DB, idx *GapMdcIndex) map[string]any {
	if idx == nil {
		idx = &GapMdcIndex{Rel: map[string]GapTaskInfo{}, Num: map[string]GapTaskInfo{}}
	}
	if db == nil {
		return map[string]any{"ts": time.Now().Unix()}
	}
	_, _ = db.Exec(`create table if not exists western_lib(name text primary key)`)
	var total, noPoster, noOverview, missingAny int64
	_ = db.QueryRow(`select count(*),
		coalesce(sum(case when i.has_poster=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_overview=0 then 1 else 0 end),0),
		coalesce(sum(case when i.has_poster=0 or i.has_overview=0 then 1 else 0 end),0)
		from item i join library l on l.id=i.library_id where i.deleted_at=0 and l.enabled=1`).Scan(&total, &noPoster, &noOverview, &missingAny)

	var epTotal, epNoPlot, itemsNoEpPlot int64
	_ = db.QueryRow(`select count(*),
		coalesce(sum(case when coalesce(mf.ep_plot,'')='' then 1 else 0 end),0),
		count(distinct case when coalesce(mf.ep_plot,'')='' then i.id end)
		from (select item_id, ep_plot from media_file where coalesce(season_no,0)>0 or coalesce(episode_no,0)>0) mf
		cross join item i on i.id=mf.item_id cross join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1`).Scan(&epTotal, &epNoPlot, &itemsNoEpPlot)

	var javTotal, linked, failed int64
	rows, err := db.Query(`select coalesce(i.num,''), l.name, coalesce(i.rel_dir,'')
		from item i join library l on l.id=i.library_id
		where i.deleted_at=0 and l.enabled=1 and ` + GapJavCond)
	if err == nil {
		for rows.Next() {
			var num, lib, rel string
			if rows.Scan(&num, &lib, &rel) != nil {
				continue
			}
			javTotal++
			key := lib + "/" + ItemFolderRel(rel)
			hit, ok := idx.Rel[key]
			if !ok {
				nn := strings.ToUpper(strings.TrimSpace(num))
				if nn != "" {
					hit, ok = idx.Num[nn]
				}
			}
			if ok {
				linked++
				if hit.Status == -1 || hit.Status == -2 {
					failed++
				}
			}
		}
		rows.Close()
	}
	return map[string]any{
		"total":            total,
		"no_poster":        noPoster,
		"no_overview":      noOverview,
		"missing_any":      missingAny,
		"episode_total":    epTotal,
		"no_ep_plot":       epNoPlot,
		"items_no_ep_plot": itemsNoEpPlot,
		"jav_total":        javTotal,
		"mdc_linked":       linked,
		"mdc_unlinked":     javTotal - linked,
		"mdc_failed":       failed,
		"mdc_task_failed":  idx.FailedTasks,
		"ts":               time.Now().Unix(),
	}
}

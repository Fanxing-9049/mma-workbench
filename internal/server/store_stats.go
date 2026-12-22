package server

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// ---- stats ----

// Stats is the payload of /api/stats.
type Stats struct {
	Total   int64            `json:"total"`
	Status  map[string]int64 `json:"status"`
	Missing map[string]int64 `json:"missing"`
	Today   map[string]int64 `json:"today"`
}

func emptyStats() *Stats {
	return &Stats{Status: map[string]int64{}, Missing: map[string]int64{}, Today: map[string]int64{}}
}

func (s *Server) mdcEnabled() bool {
	s.featMu.RLock()
	defer s.featMu.RUnlock()
	return s.feat.Mdc
}

func (s *Server) featuresSnapshot() Features {
	s.featMu.RLock()
	defer s.featMu.RUnlock()
	f := s.feat
	det := make(map[string]bool, len(f.Detected))
	for k, v := range f.Detected {
		det[k] = v
	}
	f.Detected = det
	return f
}

func (s *Server) setFeatures(f Features) {
	s.featMu.Lock()
	defer s.featMu.Unlock()
	s.feat = f
}

// computeStats mirrors compute_stats() in mma_server.py.
func (s *Server) computeStats() *Stats {
	out := emptyStats()
	if !s.mdcEnabled() {
		return out
	}
	db, err := s.mdcDB()
	if err != nil {
		return out
	}
	byStatus := map[int]int64{}
	rows, err := db.Query("select status, count(*) from task group by status")
	if err == nil {
		for rows.Next() {
			var st sql.NullInt64
			var n int64
			if rows.Scan(&st, &n) == nil && st.Valid {
				byStatus[int(st.Int64)] = n
			}
		}
		rows.Close()
	}
	for g, ss := range statusGroups {
		var sum int64
		for _, st := range ss {
			sum += byStatus[st]
		}
		out.Status[g] = sum
	}
	sel := []string{"count(*)"}
	for _, k := range missingKeys {
		sel = append(sel, fmt.Sprintf("sum(case when %s then 1 else 0 end)", taskFilters[k]))
	}
	vals := make([]sql.NullInt64, len(sel))
	ptrs := make([]any, len(sel))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := db.QueryRow("select " + strings.Join(sel, ", ") + " from task").Scan(ptrs...); err == nil {
		out.Total = vals[0].Int64
		for i, k := range missingKeys {
			out.Missing[k] = vals[i+1].Int64
		}
	}
	today := time.Now().Format("2006-01-02")
	var tt, td, tf sql.NullInt64
	db.QueryRow("select count(*), sum(case when status=2 then 1 else 0 end), sum(case when status=-1 then 1 else 0 end) "+
		"from task where substr(coalesce(started_at, created_at),1,10) = ?", today).Scan(&tt, &td, &tf)
	out.Today["total"] = tt.Int64
	out.Today["done"] = td.Int64
	out.Today["failed"] = tf.Int64
	return out
}

func (s *Server) getStats() *Stats {
	s.statsMu.Lock()
	defer s.statsMu.Unlock()
	if s.statsVal == nil || time.Since(s.statsAt) > 60*time.Second {
		s.statsVal = s.computeStats()
		s.statsAt = time.Now()
	}
	return s.statsVal
}

func (s *Server) invalidateStats() {
	s.statsMu.Lock()
	s.statsAt = time.Time{}
	s.statsMu.Unlock()
}

// statsRefresher runs in the background, refreshing stats every 60s when MDC is enabled.
func (s *Server) statsRefresher(stop <-chan struct{}) {
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if s.mdcEnabled() {
				v := s.computeStats()
				s.statsMu.Lock()
				s.statsVal = v
				s.statsAt = time.Now()
				s.statsMu.Unlock()
			}
		}
	}
}

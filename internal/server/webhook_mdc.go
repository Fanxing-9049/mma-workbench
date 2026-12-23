package server

import (
	"fmt"
	"mma/internal/store"
	"strings"
	"time"
)

// startMdcTaskWatch polls mdc_ng.db for newly failed scraping tasks and emits
// mdc.task.failed events. Historical failures present at startup are treated
// as baseline and not emitted.
func (s *Server) startMdcTaskWatch() {
	if strings.TrimSpace(s.cfgSnap().MdcDB) == "" {
		return
	}
	s.mdcWatchOnce.Do(func() {
		stop := make(chan struct{})
		s.mdcWatchMu.Lock()
		s.mdcWatchStop = stop
		s.mdcWatchMu.Unlock()
		go s.mdcTaskWatchLoop(stop)
	})
}

func (s *Server) mdcTaskWatchLoop(stop chan struct{}) {
	st := &mdcWatchState{seen: map[int64]bool{}}
	// First pass builds the baseline immediately, then poll every 30s.
	st.tick(s)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			st.tick(s)
		}
	}
}

type mdcWatchState struct {
	seen map[int64]bool
	init bool
}

func (st *mdcWatchState) tick(s *Server) {
	db, err := s.mdcDB()
	if err != nil {
		return
	}
	rows, err := queryMaps(db, `select id,number,title,error_message from task where status=-1 order by id desc limit 100`)
	if err != nil {
		return
	}
	if !st.init {
		for _, r := range rows {
			st.seen[int64(numInt(r["id"]))] = true
		}
		st.init = true
		return
	}
	if len(st.seen) > 2000 {
		cur := map[int64]bool{}
		for _, r := range rows {
			cur[int64(numInt(r["id"]))] = true
		}
		st.seen = cur
	}
	for _, r := range rows {
		id := int64(numInt(r["id"]))
		if id == 0 || st.seen[id] {
			continue
		}
		st.seen[id] = true
		num := store.PyStr(r["number"])
		title := store.PyStr(r["title"])
		errMsg := store.PyStr(r["error_message"])
		msg := fmt.Sprintf("MDC 任务失败 #%d %s %s", id, num, title)
		if errMsg != "" {
			msg += ": " + errMsg
		}
		s.emit("error", "mdc", "mdc.task.failed", msg, map[string]any{
			"task_id": id, "number": num, "title": title, "error": errMsg,
		})
	}
}

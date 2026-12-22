package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"mma/internal/store"
)

// emit records an event for the recent-events ring, SSE clients and webhooks.
func (s *Server) emit(level, category, action, message string, data map[string]any) string {
	if s == nil {
		return ""
	}
	if level == "" {
		level = "info"
	}
	enabled, _, eps := s.webhookConfig()
	matched := enabled && webhookAnyMatch(eps, level, category, action)
	// High-frequency item events are only materialized when an endpoint
	// actually subscribes to them.
	if strings.HasPrefix(action, "item.") && !matched {
		return ""
	}
	ev := webhookEvent{
		ID: newEventID(), TS: time.Now().Unix(), Level: level, Category: category,
		Action: action, Message: message, Data: data, Server: "MMA",
	}
	// Suppress repeated identical events in the in-memory ring / SSE stream so
	// a noisy source (e.g. a client polling a 404 endpoint) cannot flush the
	// recent-events history. Delivery has its own dedupe.
	if !s.webhookRingSuppressed(ev) {
		s.whMu.Lock()
		s.whRecent = append(s.whRecent, ev)
		if len(s.whRecent) > 200 {
			s.whRecent = s.whRecent[len(s.whRecent)-200:]
		}
		s.whMu.Unlock()
		if s.events != nil {
			s.events.Broadcast("event", ev)
		}
	}
	if !matched {
		return ev.ID
	}
	s.wh.Deliver(ev)
	return ev.ID
}

// webhookSilenceSec returns the ring/SSE suppression window in seconds.
// system.webhook_silence_sec: empty = 60, "0" disables suppression.
func (s *Server) webhookSilenceSec() int {
	m := s.sysCfgSnapshot()
	raw := strings.TrimSpace(store.PyStr(m["webhook_silence_sec"]))
	if raw == "" {
		return 60
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 60
	}
	if n < 0 {
		n = 0
	}
	if n > 3600 {
		n = 3600
	}
	return n
}

func (s *Server) webhookRingSuppressed(ev webhookEvent) bool {
	win := s.webhookSilenceSec()
	if win <= 0 {
		return false
	}
	key := ev.Category + "|" + ev.Action + "|" + ev.Message
	now := time.Now().Unix()
	s.whMu.Lock()
	defer s.whMu.Unlock()
	if s.whSeen == nil {
		s.whSeen = map[string]int64{}
	}
	if len(s.whSeen) > 1024 {
		for k, t := range s.whSeen {
			if now-t > int64(win) {
				delete(s.whSeen, k)
			}
		}
	}
	if t, ok := s.whSeen[key]; ok && now-t < int64(win) {
		return true
	}
	s.whSeen[key] = now
	return false
}

func (s *Server) webhookPost(ep webhookEndpoint, ev webhookEvent, body []byte) (ok bool, status int, errText string, durMs int64) {
	return s.wh.Post(ep, ev, body)
}

func (s *Server) webhookRecord(ev webhookEvent, epName, epURL string, ok bool, status int, errText string, attempts int, durMs int64) {
	st := s.ensureAuthStore()
	if st == nil || st.db == nil {
		return
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	payloadText := ""
	if b, err := json.Marshal(ev); err == nil && len(b) <= 32768 {
		payloadText = string(b)
	}
	_, _ = st.db.Exec(`insert into webhook_delivery(ts,event_id,action,level,category,message,endpoint,url,ok,status,error,attempts,duration_ms,payload)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		time.Now().Unix(), ev.ID, ev.Action, ev.Level, ev.Category, ev.Message, epName, epURL, okInt, status, errText, attempts, durMs, payloadText)
	// Keep the table bounded.
	_, _ = st.db.Exec(`delete from webhook_delivery where id <= (select coalesce(max(id),0) from webhook_delivery) - 1000`)
}

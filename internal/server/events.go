package server

import (
	"fmt"
	"net/http"
	"time"

	"mma/internal/notify"
)

// eventHub is the server-side alias of notify.Hub.
type eventHub = notify.Hub

func newEventHub() *eventHub { return notify.NewHub() }

func (s *Server) sseBroadcast(event string, payload any) {
	if s.events != nil {
		s.events.Broadcast(event, payload)
	}
}

// handleEvents implements GET /api/events (SSE).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := s.events.Subscribe()
	defer s.events.Unsubscribe(ch)
	fmt.Fprint(w, ": connected\nretry: 3000\n\n")
	fl.Flush()
	tk := time.NewTicker(25 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := fmt.Fprint(w, msg); err != nil {
				return
			}
			fl.Flush()
		case <-tk.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

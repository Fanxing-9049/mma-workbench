package server

import (
	"net/http"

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
	notify.ServeSSE(w, r, s.events)
}

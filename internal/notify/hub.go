// Package notify holds notification primitives: the SSE event hub and the
// Telegram sender. It has no dependency on server state.
package notify

import (
	"encoding/json"
	"fmt"
	"sync"
)

// Hub fans server-sent events out to all connected /api/events clients.
type Hub struct {
	mu      sync.Mutex
	clients map[chan string]struct{}
}

// NewHub returns an initialized hub.
func NewHub() *Hub {
	return &Hub{clients: map[chan string]struct{}{}}
}

// Subscribe registers a new client channel.
func (h *Hub) Subscribe() chan string {
	ch := make(chan string, 64)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

// Unsubscribe removes a client channel.
func (h *Hub) Unsubscribe(ch chan string) {
	h.mu.Lock()
	delete(h.clients, ch)
	h.mu.Unlock()
}

// Broadcast sends an SSE event to every client, dropping slow clients.
func (h *Hub) Broadcast(event string, payload any) {
	if h == nil {
		return
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	msg := fmt.Sprintf("event: %s\ndata: %s\n\n", event, string(b))
	h.mu.Lock()
	for ch := range h.clients {
		select {
		case ch <- msg:
		default:
			// Slow client: drop the message instead of blocking scans.
		}
	}
	h.mu.Unlock()
}

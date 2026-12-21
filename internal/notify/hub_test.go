package notify

import (
	"strings"
	"testing"
	"time"
)

func TestHubBroadcast(t *testing.T) {
	h := NewHub()
	ch := h.Subscribe()
	h.Broadcast("item", map[string]any{"action": "added", "id": "abc"})
	select {
	case msg := <-ch:
		if !strings.Contains(msg, "event: item") || !strings.Contains(msg, `"id":"abc"`) {
			t.Fatalf("unexpected message: %q", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("no event received")
	}
	h.Unsubscribe(ch)
	h.Broadcast("item", map[string]any{"id": "x"})
	var hNil *Hub
	hNil.Broadcast("x", nil) // must not panic
}

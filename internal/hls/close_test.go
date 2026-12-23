package hls

import "testing"

func TestManagerCloseStopsAndClearsSessions(t *testing.T) {
	m := New(Deps{})
	m.sessions["a"] = &Session{Dir: t.TempDir()}
	m.sessions["b"] = &Session{Dir: t.TempDir()}
	m.Close()
	if len(m.sessions) != 0 {
		t.Fatalf("sessions after Close = %d, want 0", len(m.sessions))
	}
}

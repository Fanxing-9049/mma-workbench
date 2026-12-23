package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type embyStatusRecorder struct {
	http.ResponseWriter
	status int
}

func (w *embyStatusRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *embyStatusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *embyStatusRecorder) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *embyStatusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) logEmbyAccess(r *http.Request, status int, dur time.Duration) {
	if status == 0 {
		status = http.StatusOK
	}
	if status < 400 {
		return
	}
	lvl := "warn"
	if status >= 500 {
		lvl = "error"
	}
	s.emit(lvl, "emby", "emby.access_error",
		fmt.Sprintf("Emby 请求失败: %s %s -> %d", r.Method, r.URL.Path, status),
		map[string]any{"method": r.Method, "path": r.URL.Path, "status": status, "ua": r.UserAgent()})
	if s.cfgSnap().DataDir == "" {
		return
	}
	path := filepath.Join(s.cfgSnap().DataDir, "emby_access.log")
	line := fmt.Sprintf("%s %s %s %d %s %s\n",
		time.Now().Format(time.RFC3339), r.Method, r.URL.Path, status,
		dur.Truncate(time.Millisecond).String(), r.UserAgent())
	s.embyLogMu.Lock()
	defer s.embyLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

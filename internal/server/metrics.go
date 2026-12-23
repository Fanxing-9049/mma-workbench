package server

import (
	"net/http"
	"runtime"
	"sync/atomic"
	"time"
)

// serverMetrics collects process and HTTP request counters for /api/metrics.
// All fields are atomic so the request wrapper adds negligible overhead.
type serverMetrics struct {
	startedAt time.Time
	total     atomic.Uint64
	inFlight  atomic.Int64
	errs      atomic.Uint64
	durNanos  atomic.Uint64
	c2xx      atomic.Uint64
	c3xx      atomic.Uint64
	c4xx      atomic.Uint64
	c5xx      atomic.Uint64
}

func newServerMetrics() serverMetrics {
	return serverMetrics{startedAt: time.Now()}
}

func (m *serverMetrics) observe(status int, d time.Duration) {
	m.total.Add(1)
	m.durNanos.Add(uint64(d))
	switch {
	case status >= 500:
		m.c5xx.Add(1)
		m.errs.Add(1)
	case status >= 400:
		m.c4xx.Add(1)
	case status >= 300:
		m.c3xx.Add(1)
	default:
		m.c2xx.Add(1)
	}
}

type metricsStatusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *metricsStatusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status = code
		w.wrote = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *metricsStatusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.status = http.StatusOK
		w.wrote = true
	}
	return w.ResponseWriter.Write(b)
}

func (w *metricsStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *metricsStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (m *serverMetrics) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		m.inFlight.Add(1)
		sw := &metricsStatusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			m.inFlight.Add(-1)
			m.observe(sw.status, time.Since(start))
		}()
		next.ServeHTTP(sw, r)
	})
}

func (s *Server) metricsSnapshot() map[string]any {
	m := &s.metrics
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	total := m.total.Load()
	avgMS := float64(0)
	if total > 0 {
		avgMS = float64(m.durNanos.Load()) / float64(total) / 1e6
	}
	uptime := int64(0)
	if !m.startedAt.IsZero() {
		uptime = int64(time.Since(m.startedAt).Seconds())
	}
	return map[string]any{
		"uptime_sec":           uptime,
		"go_version":           runtime.Version(),
		"goroutines":           runtime.NumGoroutine(),
		"requests_total":       total,
		"requests_in_flight":   m.inFlight.Load(),
		"errors_total":         m.errs.Load(),
		"avg_request_ms":       avgMS,
		"status_2xx":           m.c2xx.Load(),
		"status_3xx":           m.c3xx.Load(),
		"status_4xx":           m.c4xx.Load(),
		"status_5xx":           m.c5xx.Load(),
		"cache_generation":     s.cacheGeneration(),
		"mem_alloc_bytes":      ms.Alloc,
		"mem_sys_bytes":        ms.Sys,
		"mem_heap_inuse_bytes": ms.HeapInuse,
		"gc_cycles":            ms.NumGC,
	}
}

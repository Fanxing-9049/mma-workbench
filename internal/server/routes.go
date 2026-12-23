package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"net/url"
	"strings"
	"time"

	"mma/internal/httpapi"
)

var errBadMdc = errors.New("bad mdc value")

const taskCols = "id,number,title,actors,parse_result,image_result,metadata,status,trigger,link_mode," +
	"error_message,target_path,source_path,started_at,end_at,created_at"

// Handler returns the HTTP handler implementing the full MMA API.

func (s *Server) Handler() http.Handler {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := requestIDFromContext(r.Context())
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic serving request", "method", r.Method, "path", r.URL.Path, "rid", rid, "panic", fmt.Sprint(rec))
				// best effort: if headers were already sent this is a no-op.
				writeErr(w, 500, fmt.Sprint(rec))
			}
		}()
		if strings.HasPrefix(r.URL.Path, "/debug/pprof") {
			http.DefaultServeMux.ServeHTTP(w, r)
			return
		}
		if ep, ok := normalizeEmbyPath(r.URL.Path); ok {
			rw := &embyStatusRecorder{ResponseWriter: w}
			start := time.Now()
			s.handleEmbyCompat(rw, r, ep)
			s.logEmbyAccess(r, rw.status, time.Since(start))
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			s.handleGet(w, r)
		case http.MethodPost:
			s.handlePost(w, r)
		case http.MethodPatch, http.MethodPut, http.MethodDelete:
			if strings.HasPrefix(r.URL.Path, "/api/admin/") {
				s.handleAdmin(w, r)
				return
			}
			writeErr(w, 405, "method not allowed")
		default:
			writeErr(w, 405, "method not allowed")
		}
	})
	// httpapi.Wrap puts security headers and request id on every response,
	// including authMiddleware's own 401/login-page replies.
	return httpapi.Wrap(s.metrics.wrap(s.authMiddleware(h)))
}

// ---- response helpers (thin aliases over internal/httpapi) ----

// rawJSON is the server-side alias of httpapi.RawJSON.

type rawJSON = httpapi.RawJSON

func requestIDFromContext(ctx context.Context) string { return httpapi.RequestID(ctx) }

func writeRaw(w http.ResponseWriter, code int, ctype string, b []byte) {
	httpapi.WriteRaw(w, code, ctype, b)
}

func writeJSON(w http.ResponseWriter, code int, v any) { httpapi.WriteJSON(w, code, v) }

func writeAny(w http.ResponseWriter, code int, v any) { httpapi.WriteAny(w, code, v) }

func writeText(w http.ResponseWriter, code int, text string) { httpapi.WriteText(w, code, text) }

func writeBytes(w http.ResponseWriter, code int, b []byte, ctype string) {
	httpapi.WriteBytes(w, code, b, ctype)
}

func firstOr(q url.Values, key, def string) string {
	if v := q.Get(key); v != "" {
		return v
	}
	return def
}

func parseLimit(s string, def int) int { return httpapi.ParseLimit(s, def) }

// readBody reads at most limit bytes; tooBig is true when the body exceeds limit.

func readBody(r *http.Request, limit int64) (body []byte, tooBig bool) {
	return httpapi.ReadBody(r, limit)
}

func parseJSONBody(b []byte) (map[string]any, bool) { return httpapi.ParseJSONBody(b) }

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Path
	q := r.URL.Query()
	if strings.HasPrefix(u, "/assets/") {
		s.serveDist(w, r, "viewer", strings.TrimPrefix(u, "/"))
		return
	}
	if strings.HasPrefix(u, "/admin/assets/") {
		s.serveDist(w, r, "admin", strings.TrimPrefix(u, "/admin/"))
		return
	}
	if strings.HasPrefix(u, "/api/admin/") {
		s.handleAdmin(w, r)
		return
	}
	if !strings.HasPrefix(u, "/api/") && u != "/healthz" && u != "/img" {
		if h, ok := getRoutesEarly[u]; ok {
			h(s, w, r, q)
			return
		}
		if strings.HasPrefix(u, "/static/") {
			if h, ok := getRoutesMain[u]; ok {
				h(s, w, r, q)
				return
			}
		}
	}

	if !s.mdcEnabled() && mdcOnlyRoutes[u] {
		writeJSON(w, 404, map[string]any{"error": "mdc disabled", "code": "mdc_disabled"})
		return
	}
	if rt, ok := lookupAPIRoute(r.Method, u); ok && rt.Handler != nil {
		rt.Handler(s, w, r)
		return
	}
	writeErr(w, 404, "not found")

}

func (s *Server) handlePost(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/admin/") {
		s.handleAdmin(w, r)
		return
	}
	if r.URL.Path == "/api/action" && !s.mdcEnabled() {
		writeJSON(w, 409, map[string]any{"error": "mdc disabled", "code": "mdc_disabled"})
		return
	}
	if rt, ok := lookupAPIRoute(r.Method, r.URL.Path); ok && rt.Handler != nil {
		rt.Handler(s, w, r)
		return
	}
	writeErr(w, 404, "not found")
}

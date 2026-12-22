// Package httpapi holds transport-level HTTP helpers shared by the server:
// JSON response helpers, the unified error envelope, request ids and the outer
// middleware (security headers, status capture, 5xx/slow request logging).
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RawJSON marks a pre-serialized JSON payload written verbatim.
type RawJSON []byte

type requestIDKey struct{}

// NewRequestID returns a random 16-hex request id.
func NewRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

// WithRequestID stores id on ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the per-request id set by Wrap.
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey{}).(string); ok {
		return v
	}
	return ""
}

// WriteRaw writes bytes with explicit content type and no-store caching.
func WriteRaw(w http.ResponseWriter, code int, ctype string, b []byte) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if len(b) > 0 {
		w.Write(b)
	}
}

// WriteJSON marshals v (or writes RawJSON verbatim) as JSON.
func WriteJSON(w http.ResponseWriter, code int, v any) {
	if raw, ok := v.(RawJSON); ok {
		WriteRaw(w, code, "application/json; charset=utf-8", raw)
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{"error":"encode failed"}`)
		code = 500
	}
	WriteRaw(w, code, "application/json; charset=utf-8", b)
}

// WriteAny is an alias of WriteJSON.
func WriteAny(w http.ResponseWriter, code int, v any) { WriteJSON(w, code, v) }

// WriteText writes a plain-text body.
func WriteText(w http.ResponseWriter, code int, text string) {
	WriteRaw(w, code, "text/plain; charset=utf-8", []byte(text))
}

// WriteBytes writes bytes with the given content type.
func WriteBytes(w http.ResponseWriter, code int, b []byte, ctype string) {
	WriteRaw(w, code, ctype, b)
}

// WriteErr is the single error envelope: {"ok":false,"error":"..."}.
// The string error field is kept for existing web clients.
func WriteErr(w http.ResponseWriter, code int, msg any) {
	WriteJSON(w, code, map[string]any{"ok": false, "error": msg})
}

// statusCapture records the response status for logging.
type statusCapture struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (c *statusCapture) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *statusCapture) Write(b []byte) (int, error) {
	if !c.wrote {
		c.wrote = true
		c.status = http.StatusOK
	}
	return c.ResponseWriter.Write(b)
}

// Flush keeps SSE streaming working through the wrapper.
func (c *statusCapture) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *statusCapture) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// Wrap is the outermost middleware: assigns a request id, sets security
// headers on every response (including 401/login replies) and logs 5xx and
// slow requests.
func Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusCapture{ResponseWriter: w, status: http.StatusOK}
		rid := NewRequestID()
		r = r.WithContext(WithRequestID(r.Context(), rid))
		sw.Header().Set("X-Request-Id", rid)
		sw.Header().Set("X-Content-Type-Options", "nosniff")
		sw.Header().Set("X-Frame-Options", "SAMEORIGIN")
		sw.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(sw, r)
		d := time.Since(start)
		if sw.status >= 500 {
			slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", d.Milliseconds(), "rid", rid)
		}
		if d > time.Second {
			slog.Warn("slow request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", d.Milliseconds(), "rid", rid)
		}
	})
}

// ReadBody reads at most limit bytes; tooBig is true when the body exceeds limit.
func ReadBody(r *http.Request, limit int64) (body []byte, tooBig bool) {
	if r.ContentLength > limit {
		return nil, true
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, false
	}
	if int64(len(b)) > limit {
		return nil, true
	}
	return b, false
}

// ParseJSONBody decodes a JSON object body; an empty body is an empty object.
func ParseJSONBody(b []byte) (map[string]any, bool) {
	if len(b) == 0 {
		return map[string]any{}, true
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

// ParseLimit parses an integer query parameter, returning def when empty/bad.
func ParseLimit(s string, def int) int {
	if strings.TrimSpace(s) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// ParseIDList extracts up to 200 integer ids from req["ids"] (or a single
// req["id"]). Non-numeric elements make ok=false.
func ParseIDList(req map[string]any) ([]int64, bool) {
	raw, ok := req["ids"]
	if !ok || raw == nil {
		if idv, has := req["id"]; has && idv != nil {
			raw = []any{idv}
		} else {
			raw = []any{}
		}
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	if len(arr) > 200 {
		arr = arr[:200]
	}
	ids := make([]int64, 0, len(arr))
	for _, x := range arr {
		switch t := x.(type) {
		case float64:
			ids = append(ids, int64(t))
		case string:
			n, err := strconv.ParseInt(t, 10, 64)
			if err != nil {
				return nil, false
			}
			ids = append(ids, n)
		default:
			return nil, false
		}
	}
	return ids, true
}

package server

import (
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
)

var logSetupOnce sync.Once

// setupLogging installs the process-wide slog logger. MMA_LOG_FORMAT=json
// switches to JSON lines (text is the default); MMA_LOG_LEVEL=debug lowers
// the level. Existing log.Printf calls are routed through the same handler by
// replacing the stdlib log output with a small adapter.
func setupLogging() {
	logSetupOnce.Do(func() {
		level := slog.LevelInfo
		if strings.EqualFold(strings.TrimSpace(os.Getenv("MMA_LOG_LEVEL")), "debug") {
			level = slog.LevelDebug
		}
		opts := &slog.HandlerOptions{Level: level}
		var h slog.Handler
		if strings.EqualFold(strings.TrimSpace(os.Getenv("MMA_LOG_FORMAT")), "json") {
			h = slog.NewJSONHandler(os.Stderr, opts)
		} else {
			h = slog.NewTextHandler(os.Stderr, opts)
		}
		slog.SetDefault(slog.New(h))
		log.SetFlags(0)
		log.SetOutput(&slogWriter{})
	})
}

// slogWriter forwards stdlib log lines to slog, mapping the existing
// "[error]"/"[slow]" prefixes onto levels.
type slogWriter struct{}

func (w *slogWriter) Write(p []byte) (int, error) {
	msg := strings.TrimRight(string(p), "\n")
	if msg != "" {
		switch {
		case strings.HasPrefix(msg, "[error]"), strings.HasPrefix(msg, "[panic]"):
			slog.Error(msg)
		case strings.HasPrefix(msg, "[slow]"):
			slog.Warn(msg)
		default:
			slog.Info(msg)
		}
	}
	return len(p), nil
}

// writeErr is the single error envelope: {"ok":false,"error":"..."}.
// The string error field is kept for existing web clients.
func writeErr(w http.ResponseWriter, code int, msg any) {
	writeJSON(w, code, map[string]any{"ok": false, "error": msg})
}

func errText(args ...any) string {
	if len(args) == 0 {
		return ""
	}
	if len(args) == 1 {
		if s, ok := args[0].(string); ok {
			return s
		}
	}
	return fmt.Sprint(args...)
}

package logging

import (
	"log"
	"log/slog"
	"os"
	"strings"
	"sync"
)

var logSetupOnce sync.Once

// setupLogging installs the process-wide slog logger. MMA_LOG_FORMAT=json
// switches to JSON lines (text is the default); MMA_LOG_LEVEL=debug lowers
// the level. Existing log.Printf calls are routed through the same handler by
// replacing the stdlib log output with a small adapter.
func Setup() {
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
		log.SetOutput(&writer{})
	})
}

// slogWriter forwards stdlib log lines to slog, mapping the existing
// "[error]"/"[slow]" prefixes onto levels.
type writer struct{}

func (w *writer) Write(p []byte) (int, error) {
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

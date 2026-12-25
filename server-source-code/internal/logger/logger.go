// Package logger provides structured logging for the application.
package logger

import (
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
)

// Config for logger.
type Config struct {
	Enabled    bool
	Level      string
	JSONFormat bool
}

func redactPath(_ []string, a slog.Attr) slog.Attr {
	if a.Key == "path" && a.Value.Kind() == slog.KindString {
		a.Value = slog.StringValue(logref.Path(a.Value.String()))
	}
	return a
}

// New creates a slog.Logger based on config.
// When Enabled is false, logs are discarded.
func New(cfg Config) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: level, ReplaceAttr: redactPath}

	w := io.Discard
	if cfg.Enabled {
		w = os.Stdout
	}

	var handler slog.Handler
	if cfg.JSONFormat {
		handler = slog.NewJSONHandler(w, opts)
	} else {
		handler = slog.NewTextHandler(w, opts)
	}

	return slog.New(handler)
}

// Package logger builds the application's structured logger. It's a thin
// wrapper around the standard library's log/slog (no third-party logging
// dependency needed) that centralizes level parsing and output format so
// every part of the app gets consistently-formatted JSON logs.
package logger

import (
	"log/slog"
	"os"
	"strings"
)

// New builds a JSON-structured logger writing to stdout at the given
// level ("debug", "info", "warn", "error"; defaults to "info" for an
// unrecognized value).
func New(levelStr string) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(levelStr) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	return slog.New(handler)
}

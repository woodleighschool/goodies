// Package logging configures structured application logs and chi request logging.
package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
)

// New writes JSON logs to w at or above the configured level.
func New(w io.Writer, level string) (*slog.Logger, error) {
	var minimum slog.Level
	switch level {
	case "debug":
		minimum = slog.LevelDebug
	case "info":
		minimum = slog.LevelInfo
	case "warn":
		minimum = slog.LevelWarn
	case "error":
		minimum = slog.LevelError
	default:
		return nil, fmt.Errorf("invalid log level %q", level)
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: minimum})), nil
}

// RequestError logs an operation failure. Only cancellation of the request's
// own work is routine. A storage failure during a disconnect still matters.
func RequestError(ctx context.Context, logger *slog.Logger, message string, err error, attrs ...any) {
	level := slog.LevelError
	if ctx.Err() == context.Canceled && errors.Is(err, context.Canceled) {
		level = slog.LevelDebug
	}
	logger.Log(ctx, level, message, append(attrs, "err", err)...)
}

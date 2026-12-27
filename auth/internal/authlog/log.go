// Package authlog keeps request error handling consistent across auth adapters.
package authlog

import (
	"context"
	"errors"
	"log/slog"
)

// RequestError keeps a disconnected client's canceled work at debug level.
// A canceled sub-operation on a live request is still a failure.
func RequestError(ctx context.Context, logger *slog.Logger, message string, err error, attrs ...any) {
	level := slog.LevelError
	if ctx.Err() == context.Canceled && errors.Is(err, context.Canceled) {
		level = slog.LevelDebug
	}
	logger.Log(ctx, level, message, append(attrs, "err", err)...)
}

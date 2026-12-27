package logging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Requests records the matched chi route and outcome and recovers handler
// panics. Mount after request ID and client IP middleware.
func Requests(logger *slog.Logger) func(http.Handler) http.Handler {
	logger = logger.With("component", "http")
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			response := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				recovered := recover()
				if err, ok := recovered.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(http.ErrAbortHandler)
				}
				started := response.Status() != 0
				if recovered != nil && !started {
					http.Error(response, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
				}
				logRequest(logger, r, response.Status(), time.Since(start), recovered)
				if recovered != nil && started {
					// A partial download or stream cannot be turned into a 500.
					panic(http.ErrAbortHandler)
				}
			}()
			next.ServeHTTP(response, r)
		})
	}
}

func logRequest(logger *slog.Logger, r *http.Request, status int, elapsed time.Duration, recovered any) {
	ctx := r.Context()
	if status == 0 {
		status = http.StatusOK
	}
	level, message := slog.LevelDebug, "request completed"
	switch {
	case recovered != nil:
		level, message = slog.LevelError, "panic recovered"
	case status >= 500 && ctx.Err() == context.Canceled:
		message = "request canceled"
	case status >= 500:
		level, message = slog.LevelError, "request failed"
	case status >= 400:
		level, message = slog.LevelWarn, "request rejected"
	}
	if !logger.Enabled(ctx, level) {
		return
	}

	// Even an unmatched path can contain credentials or file names.
	path := chi.RouteContext(ctx).RoutePattern()
	if path == "" {
		path = "unmatched"
	}
	attrs := []any{
		"request_id", middleware.GetReqID(ctx),
		"method", r.Method,
		"path", path,
		"status", status,
		"duration_ms", float64(elapsed.Microseconds()) / 1000,
		"client_ip", middleware.GetClientIP(ctx),
	}
	if agent := r.UserAgent(); agent != "" {
		attrs = append(attrs, "user_agent", agent)
	}
	if recovered != nil {
		attrs = append(attrs, "stack", string(debug.Stack()))
		if err, ok := recovered.(error); ok {
			attrs = append(attrs, "err", err)
		} else {
			attrs = append(attrs, "panic_type", fmt.Sprintf("%T", recovered))
		}
	}
	logger.Log(ctx, level, message, attrs...)
}

package handler

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

func requestLoggingMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			writer := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			requestID := middleware.GetReqID(r.Context())
			writer.Header().Set("X-Request-ID", requestID)
			defer func() {
				status := writer.Status()
				if status == 0 {
					status = http.StatusOK
				}
				logger.InfoContext(r.Context(), "HTTP request",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.Int("status", status),
					slog.Duration("duration", time.Since(start)),
					slog.String("request_id", requestID),
				)
			}()
			next.ServeHTTP(writer, r)
		})
	}
}

func recoveryMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if value := recover(); value != nil {
					logger.ErrorContext(r.Context(), "panic handling HTTP request",
						slog.String("request_id", middleware.GetReqID(r.Context())),
						slog.Any("panic", value),
						slog.String("stack", string(debug.Stack())),
					)
					if writer, ok := w.(middleware.WrapResponseWriter); ok && writer.Status() != 0 {
						return
					}
					writeInternalError(w)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

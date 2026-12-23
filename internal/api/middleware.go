package api

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// WithCORS enables CORS headers for one or more comma-separated frontend origins
// (or "*") and answers OPTIONS preflight requests. Rejected origins are logged.
func WithCORS(allowedOrigin string, logger *slog.Logger, next http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}

	allowed := parseAllowedOrigins(allowedOrigin)
	wildcard := len(allowed) == 1 && allowed[0] == "*"
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, o := range allowed {
		allowedSet[o] = struct{}{}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(allowed) > 0 {
			reqOrigin := strings.TrimRight(strings.TrimSpace(r.Header.Get("Origin")), "/")
			switch {
			case wildcard:
				w.Header().Set("Access-Control-Allow-Origin", "*")
			case reqOrigin != "":
				if _, ok := allowedSet[reqOrigin]; ok {
					w.Header().Set("Access-Control-Allow-Origin", reqOrigin)
				} else {
					logger.Warn("cors origin rejected",
						"origin", reqOrigin,
						"allowed_origins", allowed,
						"path", r.URL.Path,
					)
				}
			case len(allowed) == 1:
				w.Header().Set("Access-Control-Allow-Origin", allowed[0])
			}
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func parseAllowedOrigins(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimRight(strings.TrimSpace(p), "/")
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// WithRequestLogging emits a structured slog entry for every completed HTTP request.
func WithRequestLogging(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

// WithRecovery catches unexpected panics and returns a structured 500 JSON response.
func WithRecovery(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic recovered",
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				writeError(w, logger, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected internal error occurred.", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

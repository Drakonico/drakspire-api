package api

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/drakonico/drakspire-api/internal/logging"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func clientAddress(remoteAddr string) string {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		return trimmed
	}
	return host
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
					logger.WarnContext(r.Context(), "cors origin rejected",
						logging.EventAttr("event", []string{"web"}, []string{"denied"}, "cors_origin_rejected", "failure"),
						slog.Group("http",
							slog.Group("request", slog.String("method", r.Method)),
						),
						slog.Group("url", slog.String("path", r.URL.Path)),
						slog.Group("labels",
							slog.String("cors_origin", reqOrigin),
							slog.String("cors_allowed_origins", strings.Join(allowed, ",")),
						),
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

// WithRequestLogging emits an ECS-compatible structured slog entry for every completed HTTP request.
func WithRequestLogging(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		outcome := "success"
		if rec.status >= http.StatusBadRequest {
			outcome = "failure"
		}

		attrs := []any{
			logging.TimedEventAttr("event", []string{"web"}, []string{"access"}, "http_request", outcome, time.Since(start)),
			slog.Group("http",
				slog.String("version", fmt.Sprintf("%d.%d", r.ProtoMajor, r.ProtoMinor)),
				slog.Group("request", slog.String("method", r.Method)),
				slog.Group("response",
					slog.Int("status_code", rec.status),
					slog.Int64("bytes", rec.bytes),
				),
			),
			slog.Group("url", slog.String("path", r.URL.Path)),
		}
		if addr := clientAddress(r.RemoteAddr); addr != "" {
			attrs = append(attrs, slog.Group("client", slog.String("address", addr)))
		}
		if ua := r.UserAgent(); ua != "" {
			attrs = append(attrs, slog.Group("user_agent", slog.String("original", ua)))
		}

		logger.InfoContext(r.Context(), "http request", attrs...)
	})
}

// WithRecovery catches unexpected panics and returns a structured 500 JSON response.
func WithRecovery(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.ErrorContext(r.Context(), "panic recovered",
					logging.EventAttr("event", []string{"web"}, []string{"error"}, "panic_recovered", "failure"),
					slog.Group("http",
						slog.Group("request", slog.String("method", r.Method)),
					),
					slog.Group("url", slog.String("path", r.URL.Path)),
					logging.PanicAttr(rec, string(debug.Stack())),
				)
				writeError(r.Context(), w, logger, http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected internal error occurred.", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

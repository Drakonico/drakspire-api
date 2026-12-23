// Package logging configures structured JSON logging compatible with Elastic
// Common Schema (ECS) 8.11.0 using only the Go standard library log/slog
// package.
//
// Every log entry emitted by New or NewHandler contains top-level ECS fields:
//
//   - "@timestamp": UTC RFC3339Nano timestamp
//   - "message": log message string
//   - "ecs.version": "8.11.0"
//   - "service.name": service identifier (defaults to DefaultServiceName)
//   - "log.level": lowercase level name ("debug", "info", "warn", "error")
//   - "log.origin": file name, line number, and function (when AddSource is true)
//
// Any top-level "error" attribute passed as a non-group value (for example a
// string or Go error) is normalized into an ECS error object containing
// "error.message" and "error.type" so log ingestion mappings are never broken.
//
// The package also provides typed helpers (ErrorAttr, ErrorDetails, PanicAttr,
// EventAttr, TimedEventAttr) and ParseLevel for configuring log verbosity from
// environment variables.
package logging

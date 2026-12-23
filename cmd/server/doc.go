// Command server runs Drakspire API, the strictly read-only task recommendation HTTP API for Jira Cloud.
//
// It loads runtime secrets and server settings from environment variables,
// validates the policy YAML file referenced by CONFIG_PATH, wires either the
// live Jira Cloud REST API v3 client (JIRA_MODE=jira) or the deterministic
// in-memory mock client (JIRA_MODE=mock), and serves JSON responses over HTTP.
//
// # Endpoints
//
//   - GET /api/health — readiness check and non-sensitive configuration summary.
//   - GET /api/members — selectable team members from a Jira group or config fallback.
//   - GET /api/recommendation?accountId=<id> — active WIP tasks, primary recommendation,
//     up to 5 upcoming candidates, and category/filter evaluations.
//
// # Environment Variables
//
//   - JIRA_MODE: "jira" (default) or "mock".
//   - JIRA_BASE_URL: Jira Cloud site URL (required when JIRA_MODE=jira).
//   - JIRA_EMAIL: service account email (required when JIRA_MODE=jira).
//   - JIRA_API_TOKEN: classic Atlassian API token (required when JIRA_MODE=jira).
//   - CONFIG_PATH: YAML configuration path (default "config.yaml"; falls back to
//     "config.example.yaml" in mock mode when absent).
//   - PORT: TCP listen port (default "8080").
//   - CORS_ALLOWED_ORIGIN: single origin, comma-separated origins, or "*"
//     (default "http://localhost:4321,http://127.0.0.1:4321").
//   - LOG_LEVEL: minimum log verbosity — "debug", "info" (default), "warn", or "error".
//
// # Lifecycle
//
// Logs are emitted as ECS 8.11.0 compatible structured JSON to stdout via
// internal/logging (built on log/slog). The HTTP server enforces a 10s
// ReadHeaderTimeout and drains in-flight requests for up to 10s upon receiving
// SIGINT or SIGTERM.
package main

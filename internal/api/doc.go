// Package api implements the HTTP transport layer for the recommendation service.
//
// It exposes a standard net/http handler constructed by [NewRouter] with zero
// external web framework dependencies.
//
// # Routes
//
//   - GET /api/health — service readiness and loaded configuration summary.
//   - GET /api/members — team member list from Jira group or config fallback.
//   - GET /api/recommendation?accountId=<id> — task recommendation and decision
//     transparency for the specified engineer. The accountId query parameter is
//     required and validated against ^[a-zA-Z0-9:._-]+$.
//
// # Middleware
//
// [NewRouter] wraps http.ServeMux in the following execution order:
//
//	WithRecovery → WithRequestLogging → WithCORS → ServeMux
//
// # Error Responses
//
// All 4xx and 5xx responses return an [ErrorEnvelope] JSON payload. Domain
// errors returned by [Engine] as *jira.APIError map to HTTP statuses as follows:
//
//   - INVALID_PARAMETER → 400 Bad Request
//   - JIRA_FILTER_FORBIDDEN → 403 Forbidden
//   - JIRA_FILTER_NOT_FOUND, JIRA_INVALID_QUERY → 422 Unprocessable Entity
//   - JIRA_AUTH_FAILED, JIRA_UPSTREAM_ERROR → 502 Bad Gateway
//   - INTERNAL_ERROR → 500 Internal Server Error
package api

# Architecture & Engine Logic

This document explains how the Go backend is structured, how it talks to Jira Cloud in strictly read-only mode, and how the recommendation engine computes results. For the HTTP request/response contract, see [openapi.yaml](./openapi.yaml).

## Package Layout

```text
cmd/server/
  main.go                # Entry point: JSON slog logger, env/YAML loading, client wiring, graceful shutdown
internal/
  config/
    config.go            # EnvConfig + Config YAML parsing, validation, OrderedCategories(), OrderedFilters()
  jira/
    client.go            # Client interface + strictly read-only HTTPClient (pagination, caching, timeouts)
    mock_client.go       # Deterministic in-memory JQL/fields/ORDER BY evaluator for JIRA_MODE=mock
    orderby.go           # Quote- and parenthesis-aware ORDER BY extractor
    cache.go             # Generic in-memory TTL cache
    errors.go            # Structured APIError and ErrorKind taxonomy
    types.go             # Wire/domain types for Jira filters, issues, users, and searches
  engine/
    engine.go            # Recommendation engine, FetchEngineerWIP, EvaluateCategoryQuota
    jql.go               # Safe JQL clause builders and string literal escaping
    types.go             # Domain and API response structs
  api/
    handler.go           # Engine interface, HTTP route registration (Go ServeMux), input validation
    middleware.go        # Recovery, ECS request logging, and configurable CORS middleware
    response.go          # JSON writer and APIError-to-HTTP-status mapping
  logging/
    doc.go               # Package documentation for ECS 8.11.0 slog handler
    ecs.go               # Zero-dependency ECS JSON handler, ParseLevel, and typed field helpers
```

## Interfaces & Dependency Inversion

- **`jira.Client`** abstracts all Jira Cloud interactions (`GetFilter`, `SearchJQL`, `SearchAllJQL`, `GetGroupMembers`). Production uses `*jira.HTTPClient`; `JIRA_MODE=mock` and unit tests use `*jira.MockClient` or an `httptest.NewServer` fake Jira Cloud API.
- **`api.Engine`** abstracts the recommendation service (`GetMembers`, `Recommend`) consumed by HTTP handlers so route and middleware tests stay deterministic.

## HTTP Server & Middleware Stack

`cmd/server/main.go` builds a standard `net/http` server with a `10s` `ReadHeaderTimeout`, JSON structured logging via `log/slog`, and `10s` graceful shutdown on `SIGINT`/`SIGTERM`.

Middleware wraps `http.ServeMux` in this execution order:

```text
Request → WithRecovery → WithRequestLogging → WithCORS → ServeMux Handler
```

- **`WithRecovery`** catches panics and responds with `500 INTERNAL_ERROR`.
- **`WithRequestLogging`** logs ECS `http.version`, `http.request.method`, `http.response.status_code`, `http.response.bytes`, `url.path`, `event.duration` (nanoseconds), `event.outcome`, and optional `client.address` / `user_agent.original`.
- **`WithCORS`** accepts a single origin, comma-separated origins, or `*` (logging an ECS warning with flat `labels.*` when rejecting a disallowed origin).
- **`accountId` validation** enforces `^[a-zA-Z0-9:._-]+$` before calling the engine.

## ECS 8.11.0 Structured Logging

`internal/logging` wraps the standard library `log/slog` JSON handler with zero external dependencies so every stdout log line conforms to **Elastic Common Schema (ECS) 8.11.0**:

- **Core fields:** `@timestamp` (UTC `RFC3339Nano`), `message`, `ecs.version` (`"8.11.0"`), `service.name` (`"drakspire-api"`), and `log.level` (lowercase `"debug"`, `"info"`, `"warn"`, `"error"`). Optional `log.origin` is supported via `Options.AddSource`.
- **Event & HTTP fields:** `event.kind`, `event.category`, `event.type`, `event.action`, `event.outcome`, `event.duration` (integer nanoseconds), `http.request.method`, `http.response.status_code`, `http.response.bytes`, `url.path`, `client.address`, `user_agent.original`, and `server.port`.
- **Error normalization:** Errors are emitted as ECS objects (`error.message`, `error.type`, and optional `error.code` / `error.stack_trace`). Any raw top-level `"error"` string or Go `error` passed to `slog` is automatically normalized into an ECS error object.
- **Flat labels:** Service-specific metadata (`jira_mode`, `jira_group_id`, `jira_filter_id`, `jira_status_code`, `cors_origin`, etc.) is emitted under `labels.*` as strings.
- **Level control:** Controlled via `LOG_LEVEL` (`debug`, `info`, `warn`, `error`; default `info`).

## Strictly Read-Only Jira Cloud REST API v3 Client

`internal/jira/client.go` intentionally implements **only** read-only operations:

| Operation | Jira Cloud Endpoint | Details |
| --- | --- | --- |
| Read saved filter | `GET /rest/api/3/filter/{id}` | Cached in memory for `5m` (`defaultCacheTTL`). |
| List group members | `GET /rest/api/3/group/member?groupId=<id>` | Page size `50`, capped at `100` pages, cached for `5m`. |
| Search issues | `POST /rest/api/3/search/jql` | Cursor pagination (`nextPageToken` / `isLast`), page size `100`, capped at `100` pages. |

Key implementation details:

- **Minimal field projection:** Every issue search explicitly requests only `summary`, `status`, `assignee`, `timeoriginalestimate`, `timespent`, `priority`, and `issuetype`.
- **HTTP timeout:** Outbound Jira requests use a `15s` timeout.
- **Preserving saved filter ordering:** Appending `AND` conditions to `filter = <ID>` can lose or conflict with a filter's `ORDER BY`. The client fetches the filter's raw JQL, splits off any top-level `ORDER BY` clause using a quote- and parenthesis-aware parser (`internal/jira/orderby.go`), wraps the base filter predicate with the engine's status/assignee/date clauses, and reapplies the original `ORDER BY`.
- **Structured error classification:** Failures map to `APIError` kinds (`JIRA_AUTH_FAILED`, `JIRA_FILTER_NOT_FOUND`, `JIRA_FILTER_FORBIDDEN`, `JIRA_INVALID_QUERY`, `JIRA_UPSTREAM_ERROR`), which `internal/api/response.go` converts into HTTP statuses (`403`, `422`, `502`, `500`).

## Recommendation Engine Algorithm

For `GET /api/recommendation?accountId=<id>`, `internal/engine` executes:

### 1. Cross-Category Work-In-Progress (WIP) Check

- Iterates across **all** configured categories and filters in ascending `priority` order.
- Queries tasks assigned to `accountId` with `status IN (jira.in_progress_statuses)`.
- Deduplicates issues by `issue.key`, recording the first matching `category_id`, `category_name`, and `filter_name`.
- Always returns `active_tasks` in the response regardless of quota status.

### 2. Sequential Category Evaluation

Categories are sorted strictly by ascending `priority` (`1` = highest). For each category:

- **Quota calculation (when `max_capacity_percent` is non-null):**
  - `limit_hours = team.total_capacity_hours * (max_capacity_percent / 100)`
  - Queries every filter in the category for issues matching either:
    1. `status IN (jira.in_progress_statuses)`
    2. `status IN (jira.done_statuses)` AND `<done_date_field>` within `team.quota_window`:
       - `weekly` → `startOfWeek()`
       - `monthly` → `startOfMonth()`
       - `rolling_days` → `-<rolling_days>d`
  - Deduplicates issues by `issue.key` across the category's filters so shared issues are never double-counted.
  - Sums `timeoriginalestimate / 3600.0`.
    - When `timeoriginalestimate` is `null` in Jira, uses `jira.default_estimate_hours`.
    - When `timeoriginalestimate` is explicitly `0`, preserves `0`.
  - If `consumed_hours >= limit_hours`, marks the category `quota_exhausted` (`is_exhausted: true`) and skips candidate selection for it.

- **Candidate search (when the category is eligible or unlimited):**
  - Iterates through the category's `filters` map in ascending `priority` order.
  - Queries each filter for `status IN (jira.todo_statuses) AND (assignee IS EMPTY OR assignee = "<accountId>")`, preserving the filter's `ORDER BY`.
  - Selects the first unseen candidate as the primary `recommendation` (marking its category and filter `outcome: "selected"`).
  - Continues collecting up to `5` (`engine.MaxUpcomingTasks`) additional unique eligible candidates across remaining filters and eligible categories to populate `upcoming_tasks`.
  - Never falls back to categories skipped due to exhausted quotas. If zero eligible candidates exist, returns `status: "empty_backlog"` with `recommendation: null`.

## Extensibility for Future Overview Endpoints

`FetchEngineerWIP` and `EvaluateCategoryQuota` (returning `QuotaMetrics` with `InProgressCount`, `DoneCount`, `UniqueIssueCount`, `ConsumedHours`, `LimitHours`, and `IsExhausted`) are already factored out in `internal/engine` so a future team-overview endpoint (e.g., `GET /api/overview`) can reuse them without refactoring.

## GoDoc Reference

All packages (`cmd/server`, `internal/api`, `internal/config`, `internal/engine`, `internal/jira`, `internal/logging`) carry package-level `doc.go` comments and runnable `Example*` tests. View or serve them locally with:

```bash
make doc        # Print package docs and examples (go doc -all -ex)
make doc-serve  # Serve interactive HTML GoDoc locally (go doc -http)
```

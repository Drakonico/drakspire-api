# Configuration Reference

All runtime credentials and server settings are provided through **environment variables**, while team capacity, Jira status mappings, and priority-ordered categories live in **`config.yaml`**.

> **Security rule:** Never place `JIRA_BASE_URL`, `JIRA_EMAIL`, or `JIRA_API_TOKEN` inside `config.yaml`.

## Environment Variables

Copy [.env.example](../.env.example) to `.env` for local development, or inject these variables at runtime via your container platform or secret manager.

| Variable | Required | Default | Description |
| --- | --- | --- | --- |
| `JIRA_MODE` | No | `jira` | `jira` for live read-only Jira Cloud API, or `mock` for deterministic local testing with zero Jira calls. |
| `JIRA_BASE_URL` | When `JIRA_MODE=jira` | `https://mock-jira.example.atlassian.net` (mock) | Your Jira Cloud site URL (e.g., `https://your-domain.atlassian.net`). |
| `JIRA_EMAIL` | When `JIRA_MODE=jira` | — | Dedicated Jira Cloud service account email address. |
| `JIRA_API_TOKEN` | When `JIRA_MODE=jira` | — | Classic Atlassian API token (see [deployment.md](./deployment.md)). |
| `CONFIG_PATH` | No | `config.yaml` | Path to YAML configuration. In `JIRA_MODE=mock`, falls back to `config.example.yaml` when `config.yaml` is missing. |
| `PORT` | No | `8080` | TCP port the HTTP server listens on. |
| `CORS_ALLOWED_ORIGIN` | No | `http://localhost:4321,http://127.0.0.1:4321` | Allowed browser origin(s): a single origin, comma-separated list, or `*`. |
| `LOG_LEVEL` | No | `info` | Minimum ECS JSON log level: `debug`, `info`, `warn` (or `warning`), or `error`. |

## `config.yaml` Reference

Start from [config.example.yaml](../config.example.yaml).

### `team`

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `total_capacity_hours` | number | Yes | Static total team capacity (hours) for the configured `quota_window`. |
| `quota_window.type` | string | Yes | One of `"weekly"`, `"monthly"`, or `"rolling_days"`. |
| `quota_window.rolling_days` | integer | When `rolling_days` | Positive number of trailing days (`-<N>d` in JQL). |
| `jira_group_id` | string | No | Jira Cloud group UUID for dynamic member fetching via `GET /rest/api/3/group/member`. |
| `members` | list | No | Static fallback list (`display_name`, `account_id`) used when `jira_group_id` is empty, fails due to permissions, or returns no active users. |

### `jira`

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `todo_statuses` | list of strings | Yes | Status names representing tasks ready to be picked up. |
| `in_progress_statuses` | list of strings | Yes | Status names shown in the engineer WIP banner and counted toward category quotas. |
| `done_statuses` | list of strings | Yes | Completed status names counted toward quotas when `done_date_field` falls inside `quota_window`. |
| `done_date_field` | string | Yes | Jira date field used for quota scoping (e.g., `"resolutiondate"`, `"statusCategoryChangedDate"`, or `"cf[10010]"`). Validated against `^([a-zA-Z][a-zA-Z0-9_]*\|cf\[\d+\])$`. |
| `default_estimate_hours` | number | No | Applied when `timeoriginalestimate` is `null` in Jira. An explicit `0` in Jira is preserved as `0`. |

### `categories`

`categories` is a **map** keyed by a stable category ID (e.g., `bau`, `projects`), evaluated strictly in ascending `priority` order.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `priority` | integer | Yes | Unique positive integer (`1` = highest priority). |
| `name` | string | Yes | Human-readable label returned to the frontend. |
| `max_capacity_percent` | number or `null` | No | Maximum share of `team.total_capacity_hours` allowed (0–100). Omit or set `null` for unlimited capacity. |
| `filters` | map | Yes | Non-empty map of saved Jira filters keyed by filter ID (below). |

### `categories.<id>.filters`

Each category's `filters` is a **map** keyed by a stable filter ID (e.g., `critical_incidents`), evaluated strictly in ascending `priority` order within that category.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `priority` | integer | Yes | Unique positive integer within the parent category (`1` = highest priority). |
| `name` | string | Yes | Display name shown in the recommendation card and decision summary. |
| `jira_filter_id` | integer | Yes | Numeric ID of the saved filter in Jira Cloud. |

## How to Find Jira Cloud IDs

| ID | Where to Find It in Jira Cloud |
| --- | --- |
| **`jira_filter_id`** | Open the saved filter in Jira (**Filters → View all filters** → select filter). The URL ends with `/issues/?filter=10001` — use `10001`. |
| **`jira_group_id`** | Go to **Atlassian Administration → Directory → Groups**, open the team group, and copy the UUID from the browser URL. |
| **`account_id`** | Open a user's Atlassian profile (**Teams / People** → select user). The URL contains `/people/<accountId>` (e.g., `5b10ac8d82e05b22cc7d4ef5`). |

## Saved Filter Rules in Jira Cloud

Every filter referenced in `config.yaml` should follow three rules:

1. **Include a bounding scope** (e.g., `project = ENG`): Jira's `/rest/api/3/search/jql` rejects unbounded JQL queries with HTTP `400`.
2. **Do not exclude `in_progress_statuses` or `done_statuses`**: The engine queries the same saved filters to calculate WIP warnings and quota usage.
3. **Share filters with the service account**: Private filters owned by another user fail with `403` / `404`.

## Local Mock Mode (`JIRA_MODE=mock`)

When `JIRA_MODE=mock`, `internal/jira/mock_client.go` evaluates real JQL predicates, `ORDER BY` sorting, and `fields` projection against a shared in-memory dataset.

With the default `config.example.yaml`, `Operations / BAU` has `34h / 32h` consumed (`quota_exhausted`; raising `max_capacity_percent` flips it to `selected`). Demo personas returned by `GET /api/members`:

| Persona | `account_id` | Typical Result (default `config.example.yaml`) |
| --- | --- | --- |
| **Alex Rivera** | `mock-eng-alex` | 2 deduplicated WIP tasks (`OPS-104`, `DEV-209`), recommended `DEV-312` (*Already assigned to you*, `4h`) + 5 upcoming tasks (`DEV-315`..`DEV-329`). |
| **Sam Patel** | `mock-eng-sam` | 1 WIP task (`DEV-215`), recommended `DEV-315` (*Unassigned*, `2h`) + 4 upcoming tasks (`DEV-318` with default estimate through `DEV-334`). |
| **Jordan Lee** | `mock-eng-jordan` | 0 WIP tasks, recommended `DEV-315` (*Unassigned*, `2h`) + 4 upcoming tasks. |

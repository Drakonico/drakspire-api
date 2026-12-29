# Drakspire API

Strictly read-only Go REST API that evaluates priority-ordered Jira Cloud categories, saved filters, and capacity quotas from `config.yaml` to recommend an engineer's next task.

## Highlights

- **Strictly read-only:** Only calls `GET /rest/api/3/filter/{id}`, `GET /rest/api/3/group/member`, and read-only `POST /rest/api/3/search/jql`.
- **Priority & quota engine:** Evaluates categories and per-category saved filters in priority order, deduplicates WIP and quota hours by issue key, preserves Jira `ORDER BY`, and never falls back to quota-exhausted categories.
- **Zero-credential local testing:** Ships with `JIRA_MODE=mock` powered by a real in-memory JQL and `ORDER BY` evaluator.
- **Container-ready:** Multi-arch (`linux/amd64`, `linux/arm64`) non-root Docker images published to `ghcr.io/drakonico/drakspire-api` when a GitHub Release is published.
- **Kubernetes-ready:** Subchart-friendly Helm chart published to `oci://ghcr.io/drakonico/charts/drakspire-api` with Restricted PSS defaults and JSON Schema validation.

## Quick Start (Mock Mode)

Run the API locally without Jira Cloud credentials (Go 1.24+):

```bash
make run-mock
```

Or run the containerized mock server with Docker:

```bash
make docker-run-mock
```

Verify it is running:

```bash
curl -s http://localhost:8080/api/health
```

## API Endpoints

Full machine-readable contract: **[docs/openapi.yaml](./docs/openapi.yaml)** (OpenAPI 3.1.0).

| Method & Path | Purpose |
| --- | --- |
| `GET /api/health` | Service status, Jira mode (`jira`/`mock`), and loaded config summary. |
| `GET /api/members` | Selectable team members from Jira group or static config fallback. |
| `GET /api/recommendation?accountId=<id>` | Active WIP tasks, primary recommendation, up to 5 upcoming tasks, and category/filter evaluations. |

## Documentation

| Goal | Document |
| --- | --- |
| Deploy for a team (Jira token, GHCR, Compose, Kubernetes/Helm, troubleshooting) | [docs/deployment.md](./docs/deployment.md) |
| Install or embed the Helm chart in Kubernetes | [charts/drakspire-api/README.md](./charts/drakspire-api/README.md) |
| Configure `config.yaml`, env vars, Jira IDs, and mock personas | [docs/configuration.md](./docs/configuration.md) |
| Inspect the official API contract (OpenAPI 3.1.0) | [docs/openapi.yaml](./docs/openapi.yaml) |
| Understand the Go packages, Jira v3 client, and engine algorithm | [docs/architecture.md](./docs/architecture.md) |
| Contribute and follow the development/release workflow | [CONTRIBUTING.md](./CONTRIBUTING.md) |
| Report vulnerabilities and review security boundaries | [SECURITY.md](./SECURITY.md) |

## Companion Frontend

This API powers the static Astro 7 + Tailwind CSS v4 + Preact Islands web app (**Drakspire Web**, `drakspire-web` / `../frontend` in the dual-repo workspace). Point the frontend at this server using `DRAKSPIRE_API_URL` (default `http://localhost:8080`).

## License

Licensed under the [MIT License](./LICENSE).

# Security Policy

## Reporting a Vulnerability

Please do **not** open a public issue for security vulnerabilities.

Instead, report suspected vulnerabilities privately through GitHub's **Security Advisories** ("Report a vulnerability") on this repository, including:

- A description of the issue and its potential impact.
- Steps to reproduce or a minimal proof of concept.
- Any affected configuration or version details.

We will acknowledge reports and work on a fix and disclosure timeline privately.

## Security Model

- **Strictly read-only Jira integration:** The backend only calls `GET /rest/api/3/filter/{id}`, `GET /rest/api/3/group/member`, and read-only `POST /rest/api/3/search/jql`. No Jira issues or settings are modified.
- **Credential handling:** Jira credentials (`JIRA_EMAIL`, `JIRA_API_TOKEN`, `JIRA_BASE_URL`) are loaded exclusively from runtime environment variables—never from `config.yaml` and never exposed to the frontend.
- **Secret management:** In staging and production, inject `JIRA_API_TOKEN` using a secret manager (AWS Secrets Manager, Kubernetes Secrets synced via External Secrets Operator, HashiCorp Vault, GCP Secret Manager, etc.) and rotate tokens regularly.
- **Input validation:** `accountId` query parameters and `jira.done_date_field` are validated against strict allowlist patterns, and JQL string literals are escaped.
- **Container hardening:** The Docker image runs as an unprivileged non-root user (`appuser`, UID `10001`).

## Safe Issue & PR Reporting

When filing bugs or pull requests, **never** paste:

- Jira API tokens or Basic Auth headers.
- Real Jira Cloud tenant domains, private filter IDs, group UUIDs, or personal Atlassian account IDs.
- Raw production `.env` or `config.yaml` files.

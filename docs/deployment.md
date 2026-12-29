# Deployment & Operations Guide

This guide is for operators and team leads deploying the recommendation API for an engineering team. If you are developing features locally, see [CONTRIBUTING.md](../CONTRIBUTING.md).

## 1. Create a Read-Only Jira Cloud Service Account & Token

Use a dedicated service account instead of a personal Atlassian account so access is auditable, easy to rotate, and unaffected by team changes.

### Minimum Permissions

| Permission / Access | Required? | Why It Is Needed |
| --- | --- | --- |
| **Browse Projects** (project permission) | Yes | Allows `POST /rest/api/3/search/jql` to read issues inside projects referenced by your saved filters. |
| **View / Share access** on every `jira_filter_id` | Yes | Allows `GET /rest/api/3/filter/{id}` to read filter JQL and `ORDER BY`. Private filters fail with `403` / `404`. |
| **Create / Edit / Transition / Delete** | No | Never grant write permissions — this service is strictly read-only. |
| **Administer Jira** (global permission) | Optional | Required by Jira Cloud only for `GET /rest/api/3/group/member?groupId=<id>`. |

> **Least-privilege tip:** To avoid granting **Administer Jira**, leave `team.jira_group_id` empty in `config.yaml` and maintain `team.members` directly.

### Generate a Classic API Token

1. Sign in to Atlassian as the service account.
2. Open **[Atlassian API Tokens](https://id.atlassian.com/manage-profile/security/api-tokens)**.
3. Click **Create API token** to create a **standard (classic) API token**.
   > **Important:** Do **not** use a **scoped API token**. Scoped tokens target `https://api.atlassian.com/ex/jira/<cloudId>` and return `401 Unauthorized` against `https://<your-domain>.atlassian.net`, which this backend uses for both REST API v3 calls and `/browse/<KEY>` links.
4. Name the token (e.g., `drakspire-readonly`), pick an expiration matching your rotation policy, and copy it immediately.
5. Verify credentials and filter visibility before starting the server:

   ```bash
   curl -sS -u "service-account@example.com:<YOUR_API_TOKEN>" \
     -H "Accept: application/json" \
     "https://your-domain.atlassian.net/rest/api/3/filter/<FILTER_ID>" | head -c 400
   ```

   An HTTP `200` response containing `"id"`, `"name"`, and `"jql"` confirms access.

## 2. Secret Management & Token Rotation

Never commit `.env` files, embed credentials in `config.yaml`, or bake secrets into Docker images. Inject `JIRA_API_TOKEN` (and optionally `JIRA_EMAIL` / `JIRA_BASE_URL`) at runtime:

- **AWS Secrets Manager / SSM Parameter Store:** Reference the secret ARN in ECS task definitions (`secrets`) or sync into Kubernetes with External Secrets Operator.
- **Kubernetes:** Sync secrets into a Kubernetes `Secret` via External Secrets Operator or Vault Agent Injector and inject via `valueFrom.secretKeyRef`.
- **HashiCorp Vault / GCP Secret Manager / 1Password CLI:** Inject environment variables at launch without writing them to disk (e.g., `op run --env-file=.env.tpl -- ./server`).

**Zero-downtime rotation:**
1. Create a new classic API token in Atlassian for the service account.
2. Update `JIRA_API_TOKEN` in your secret manager.
3. Restart / roll the backend deployment so it reads the new token.
4. Revoke the old token in Atlassian API Tokens.

## 3. Deployment Options

### Published Container Image (GHCR)

Release tags automatically publish signed, multi-arch (`linux/amd64`, `linux/arm64`) container images to GitHub Container Registry with SBOM and provenance attestations:

- Stable release: `ghcr.io/drakonico/drakspire-api:latest` or pinned `ghcr.io/drakonico/drakspire-api:0.1.1` (also published with major/minor aliases such as `:0.1` and `:0`)
- Snapshot prerelease (`develop`): `ghcr.io/drakonico/drakspire-api:0.1.1-snapshot.1`

The image runs as non-root user `appuser` (UID `10001`), listens on `PORT` (default `8080`), and includes a built-in `HEALTHCHECK` against `GET /api/health`.

### Option A — Docker Run

```bash
docker run -d --name drakspire-api \
  --restart unless-stopped \
  -p 8080:8080 \
  --env-file /path/to/runtime.env \
  -e CONFIG_PATH=/app/config.yaml \
  -e CORS_ALLOWED_ORIGIN=https://drakspire.internal.example.com \
  -v /path/to/config.yaml:/app/config.yaml:ro \
  ghcr.io/drakonico/drakspire-api:latest
```

To build locally instead of pulling from GHCR:

```bash
make docker-build
```

### Option B — Docker Compose

```yaml
services:
  drakspire-api:
    image: ghcr.io/drakonico/drakspire-api:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    env_file:
      - ./runtime.env
    environment:
      CONFIG_PATH: /app/config.yaml
      CORS_ALLOWED_ORIGIN: https://drakspire.internal.example.com
    volumes:
      - ./config.yaml:/app/config.yaml:ro
    read_only: true
```

Binding `127.0.0.1:8080:8080` keeps the API off public interfaces so you can place a TLS/SSO reverse proxy in front of it.

### Option C — Kubernetes (Helm Chart — Recommended)

Deploy with the published OCI Helm chart (supports standalone use and umbrella/subchart composition):

```bash
helm upgrade --install drakspire-api oci://ghcr.io/drakonico/charts/drakspire-api \
  --namespace drakspire --create-namespace \
  -f my-values.yaml
```

For mock mode, `existingSecret` setup, subchart dependency patterns, `extraObjects`, and all configuration values, see [charts/drakspire-api/README.md](../charts/drakspire-api/README.md).

#### Raw Manifest Reference

If you prefer managing plain Kubernetes YAML without Helm:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: drakspire-api
spec:
  replicas: 1
  selector:
    matchLabels:
      app: drakspire-api
  template:
    metadata:
      labels:
        app: drakspire-api
    spec:
      containers:
        - name: server
          image: ghcr.io/drakonico/drakspire-api:latest
          ports:
            - containerPort: 8080
          env:
            - name: JIRA_MODE
              value: "jira"
            - name: JIRA_BASE_URL
              value: "https://your-domain.atlassian.net"
            - name: JIRA_EMAIL
              valueFrom:
                secretKeyRef:
                  name: drakspire-credentials
                  key: JIRA_EMAIL
            - name: JIRA_API_TOKEN
              valueFrom:
                secretKeyRef:
                  name: drakspire-credentials
                  key: JIRA_API_TOKEN
            - name: CONFIG_PATH
              value: "/config/config.yaml"
            - name: CORS_ALLOWED_ORIGIN
              value: "https://drakspire.internal.example.com"
          volumeMounts:
            - name: config
              mountPath: /config
              readOnly: true
          readinessProbe:
            httpGet:
              path: /api/health
              port: 8080
            initialDelaySeconds: 5
            periodSeconds: 15
          livenessProbe:
            httpGet:
              path: /api/health
              port: 8080
            initialDelaySeconds: 10
            periodSeconds: 30
      volumes:
        - name: config
          configMap:
            name: drakspire-config
```

### Option D — Compiled Binary (systemd / Bare Metal)

```bash
go build -trimpath -ldflags="-s -w" -o drakspire-api ./cmd/server
```

Run it under `systemd` with `EnvironmentFile=/etc/drakspire/env` (mode `0600`), `CONFIG_PATH=/etc/drakspire/config.yaml`, and a dedicated unprivileged system user.

## 4. Networking, CORS & Access Control

> **Important security boundary:** This MVP has **no built-in user login or API authentication**. Any caller who can reach the backend can list configured team members and query recommended issue keys/summaries/links for any valid `accountId`.

When deploying for a team:

1. **Restrict network access:** Deploy on a private network, corporate VPN, Tailscale tailnet, or behind an authenticating reverse proxy / SSO layer (e.g., OAuth2 Proxy, Cloudflare Access, internal ingress with SSO).
2. **Pin `CORS_ALLOWED_ORIGIN`:** Set it to the exact scheme, host, and non-standard port of your hosted frontend (e.g., `https://drakspire.internal.example.com`). Avoid `*` on shared or internet-reachable hosts.
3. **Match HTTPS schemes:** When the frontend is served over `https://`, expose the backend over `https://` as well; browsers block HTTP requests from HTTPS pages (mixed content).

## 5. Troubleshooting

| Symptom / Error Code | Likely Cause | Fix |
| --- | --- | --- |
| Browser shows `BACKEND_UNREACHABLE` | Wrong `DRAKSPIRE_API_URL` baked into frontend, server down, mixed-content HTTP block, or CORS mismatch. | Check `GET /api/health`, check server logs for rejected CORS origin warnings, and verify `CORS_ALLOWED_ORIGIN` matches the exact browser origin. |
| `JIRA_AUTH_FAILED` (`502`, Jira `401`) | Invalid email/token, expired token, or a **scoped** API token used against `*.atlassian.net`. | Re-verify with the `curl` command in Step 1 using a **classic** API token. |
| `JIRA_FILTER_FORBIDDEN` (`403`) | Configured saved filter is private or not shared with the service account. | Share the filter with the service account or its group in Jira Cloud. |
| `JIRA_FILTER_NOT_FOUND` (`422`, Jira `404`) | Wrong `jira_filter_id`, deleted filter, or invisible private filter. | Confirm the numeric ID from `/issues/?filter=<ID>` and ensure sharing permissions. |
| `JIRA_INVALID_QUERY` (`422`, Jira `400`) | Unbounded JQL query or invalid `done_date_field`. | Add a bounding clause (e.g., `project = ENG`) to the saved filter and verify `jira.done_date_field` in `config.yaml`. |
| `/api/members` returns `config_fallback` or `[]` | `team.jira_group_id` empty, service account lacks *Administer Jira*, or group has no active users. | Either grant *Administer Jira* or populate `team.members` in `config.yaml` (see [configuration.md](./configuration.md)). |
| Filter cache feels stale after changing Jira JQL | Saved filters and group memberships are cached in memory for 5 minutes. | Wait up to 5 minutes or restart the backend process. |

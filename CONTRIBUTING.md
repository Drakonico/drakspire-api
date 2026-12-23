# Contributing

Thank you for contributing! This backend is a strictly read-only Go REST API for recommending the next task from Jira Cloud.

## Prerequisites

- Go 1.24+
- Optional: Docker (for container builds/mock runs), `pre-commit` (for local git hooks), `golangci-lint`, and `govulncheck`

## Branching & Release Model

This repository uses two long-lived branches with automated `semantic-release` ([.releaserc.json](./.releaserc.json)):

- **`develop`** — Default integration branch. **Open all feature and fix pull requests against `develop`.** Merges publish snapshot prereleases (`vX.Y.Z-snapshot.N`).
- **`master`** — Production release branch. Promotions from `develop` to `master` publish stable releases (`vX.Y.Z`), update `CHANGELOG.md`, and trigger GHCR container publishing.

Version bumps are derived automatically from [Conventional Commits](https://www.conventionalcommits.org/):

- `feat:` → minor bump (`0.1.0` → `0.2.0`)
- `fix:` → patch bump (`0.1.0` → `0.1.1`)
- `feat!:` or `BREAKING CHANGE:` → major bump (`0.x.y` → `1.0.0`)
- `docs:`, `refactor:`, `test:`, `chore:` → no release unless combined with `feat`/`fix`/breaking

## Step-by-Step Development Workflow

1. **Fork/clone and branch from `develop`:**

   ```bash
   git checkout develop
   git pull origin develop
   git checkout -b feat/short-description
   ```

2. **Run the server locally:**
   - **Mock mode (recommended, no Jira credentials needed):**
     ```bash
     make run-mock
     ```
   - **Live Jira mode:** Copy `.env.example` to `.env` and `config.example.yaml` to `config.yaml`, configure your read-only service account (see [docs/deployment.md](./docs/deployment.md)), then run `make run`.
   - **Pairing with the frontend without Docker:** With `make run-mock` (or `make run`) listening on `:8080`, run `make dev` in `../frontend` — default `CORS_ALLOWED_ORIGIN` already permits `http://localhost:4321` and `http://127.0.0.1:4321`.

3. **Make your changes:**
   - Keep the **read-only guarantee**: only issue `GET /rest/api/3/filter/{id}`, `GET /rest/api/3/group/member`, and read-only `POST /rest/api/3/search/jql`. Do not add write/mutation endpoints.
   - Keep tests deterministic using mocked `jira.Client` implementations or `httptest.NewServer`. Prefer full-stack wire tests so real Jira Cloud REST API v3 quirks (`fields` projection, `nextPageToken` pagination, error mapping, CORS) remain covered.
   - Never include real Jira tokens, tenant URLs, group UUIDs, emails, or personal Atlassian account IDs in tests, fixtures, or docs. Use synthetic placeholders (e.g., `00000000-0000-4000-8000-000000000001`).
   - Update [docs/openapi.yaml](./docs/openapi.yaml), [config.example.yaml](./config.example.yaml), and relevant `docs/*.md` files whenever API contracts or configuration change.

4. **Install local hooks and run verification (mirroring CI):**

   Install the `pre-commit` and `commit-msg` hooks once so formatting, `go mod tidy`, `go vet`, `golangci-lint`, race tests, build, and Conventional Commit messages run automatically before every commit:

   ```bash
   make hooks
   ```

   Run checks manually at any time:

   ```bash
   make fmt
   make tidy-check
   make lint
   make verify
   make pre-commit
   ```

   If installed, also run:

   ```bash
   make vulncheck
   make docker-build
   ```

   To preview or browse Go package documentation and runnable `Example*` tests locally:

   ```bash
   make doc        # Print GoDoc and examples via go doc -all -ex
   make doc-serve  # Serve HTML GoDoc locally via go doc -http
   ```

5. **Commit using Conventional Commits and open a PR targeting `develop`:**

   ```bash
   git commit -m "feat: add concise description"
   git push -u origin feat/short-description
   ```

   All PRs targeting `develop` or `master` validate both commit messages and the PR title against Conventional Commits.

## CI Workflows

- **[.github/workflows/verify.yml](./.github/workflows/verify.yml)** — Runs on pushes to `develop`/`master` and PRs to `develop`: Go test matrix (`1.24`–`1.27`) with `-race -shuffle=on -count=1`, `go mod tidy` diff check, `go vet`, `gofmt` + `golangci-lint`, and `govulncheck`.
- **[.github/workflows/verify-commits.yml](./.github/workflows/verify-commits.yml)** — Runs on all PRs to `develop`/`master` (including title/body edits): validates Conventional Commits for both the commit range and the PR title.
- **[.github/workflows/trivy.yaml](./.github/workflows/trivy.yaml)** — Runs on pushes to `develop`/`master`, PRs to `develop`, weekly Friday schedule, and manual dispatch: builds the Docker image, scans with Trivy (`CRITICAL,HIGH`, ignoring unfixed), and uploads SARIF results to the GitHub Security tab.
- **[.github/workflows/release.yml](./.github/workflows/release.yml)** — Runs `semantic-release` on pushes to `develop`/`master`, then updates `CHANGELOG.md`, pushes tags, and creates GitHub Releases.
- **[.github/workflows/docker.yml](./.github/workflows/docker.yml)** — Runs when a GitHub Release is published: Trivy SARIF scan followed by multi-arch (`linux/amd64`, `linux/arm64`) build & push to GHCR with SBOM and provenance attestations.
- **[.github/dependabot.yml](./.github/dependabot.yml)** — Weekly grouped `gomod`, `docker`, and `github-actions` update PRs targeting `develop`.

## Pull Request Checklist

- [ ] Branched from and targeting `develop` (unless promoting `develop` → `master`).
- [ ] `make verify` passes cleanly (including `-race`).
- [ ] New or changed behavior is covered by tests.
- [ ] [docs/openapi.yaml](./docs/openapi.yaml), [config.example.yaml](./config.example.yaml), and docs are updated if contracts or config changed.
- [ ] Commits follow Conventional Commits.
- [ ] No credentials, `.env` files, personal Jira IDs, or real tenant data are included.

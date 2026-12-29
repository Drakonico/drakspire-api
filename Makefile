.DEFAULT_GOAL := help

GO ?= go
BINARY := bin/server
DOCKER ?= docker
IMAGE ?= drakspire-api:local
PORT ?= 8080
CORS_ALLOWED_ORIGIN ?= http://localhost:4321,http://127.0.0.1:4321
PRE_COMMIT ?= pre-commit
HELM ?= helm
HELM_DOCS ?= helm-docs
CHART_DIR := charts/drakspire-api
GOLANGCI_LINT ?= golangci-lint
GOVULNCHECK ?= govulncheck

.PHONY: help build run run-mock test test-race vet fmt fmt-check tidy-check lint vulncheck doc doc-serve helm-docs helm-lint helm-template hooks pre-commit verify docker-build docker-run-mock clean

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build server binary to ./bin/server
	$(GO) build -o $(BINARY) ./cmd/server

run: ## Run the API server locally (uses JIRA_MODE from env, defaults to jira)
	$(GO) run ./cmd/server

run-mock: ## Run the API server locally in JIRA_MODE=mock (no Jira credentials needed)
	JIRA_MODE=mock PORT=$(PORT) CORS_ALLOWED_ORIGIN="$(CORS_ALLOWED_ORIGIN)" $(GO) run ./cmd/server

test: ## Run unit tests
	$(GO) test -count=1 ./...

test-race: ## Run unit tests with race detector and shuffled order
	$(GO) test -v -race -shuffle=on -count=1 ./...

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go source files
	gofmt -s -w .

fmt-check: ## Check Go source formatting without modifying files
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

tidy-check: ## Verify go.mod and go.sum are tidy with no diff
	$(GO) mod tidy
	git diff --exit-code go.mod go.sum

lint: ## Run golangci-lint against .golangci.yml
	@if ! command -v $(GOLANGCI_LINT) >/dev/null 2>&1; then \
		echo "Error: '$(GOLANGCI_LINT)' CLI not found."; \
		echo "Install it first: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest"; \
		exit 1; \
	fi
	$(GOLANGCI_LINT) run --timeout 5m

vulncheck: ## Run govulncheck for reachable vulnerabilities
	@if ! command -v $(GOVULNCHECK) >/dev/null 2>&1; then \
		echo "Error: '$(GOVULNCHECK)' CLI not found."; \
		echo "Install it first: go install golang.org/x/vuln/cmd/govulncheck@latest"; \
		exit 1; \
	fi
	$(GOVULNCHECK) ./...

hooks: ## Install local pre-commit and commit-msg Git hooks
	@if ! command -v $(PRE_COMMIT) >/dev/null 2>&1; then \
		echo "Error: '$(PRE_COMMIT)' CLI not found."; \
		echo "Install it first, e.g. 'pipx install pre-commit' or 'pip install pre-commit', then re-run 'make hooks'."; \
		exit 1; \
	fi
	$(PRE_COMMIT) install
	$(PRE_COMMIT) install --hook-type commit-msg

pre-commit: ## Run all pre-commit hooks across all files
	@if ! command -v $(PRE_COMMIT) >/dev/null 2>&1; then \
		echo "Error: '$(PRE_COMMIT)' CLI not found."; \
		echo "Install it first, e.g. 'pipx install pre-commit' or 'pip install pre-commit', then re-run 'make pre-commit'."; \
		exit 1; \
	fi
	$(PRE_COMMIT) run --all-files

doc: ## Print GoDoc documentation and examples for all packages
	@for pkg in ./cmd/server ./internal/api ./internal/config ./internal/engine ./internal/jira ./internal/logging; do \
		echo "=== $$pkg ==="; \
		$(GO) doc -all -ex "$$pkg"; \
	done

doc-serve: ## Serve interactive HTML GoDoc locally (Go 1.25+)
	$(GO) doc -http

helm-docs: ## Regenerate Helm chart README.md from Chart.yaml, values.yaml, and README.md.gotmpl
	@if ! command -v $(HELM_DOCS) >/dev/null 2>&1; then \
		echo "Error: '$(HELM_DOCS)' CLI not found."; \
		echo "Install it first: go install github.com/norwoodj/helm-docs/cmd/helm-docs@v1.14.2"; \
		exit 1; \
	fi
	$(HELM_DOCS) --chart-search-root=charts --template-files=README.md.gotmpl

helm-lint: ## Lint the Helm chart in strict mode
	@if ! command -v $(HELM) >/dev/null 2>&1; then \
		echo "Error: '$(HELM)' CLI not found."; \
		echo "Install Helm v3+: https://helm.sh/docs/intro/install/"; \
		exit 1; \
	fi
	$(HELM) lint --strict $(CHART_DIR)
	$(HELM) lint --strict $(CHART_DIR) --set jira.mode=mock

helm-template: ## Render Helm chart manifests locally (mock mode)
	@if ! command -v $(HELM) >/dev/null 2>&1; then \
		echo "Error: '$(HELM)' CLI not found."; \
		echo "Install Helm v3+: https://helm.sh/docs/intro/install/"; \
		exit 1; \
	fi
	$(HELM) template drakspire-api $(CHART_DIR) --set jira.mode=mock

verify: vet test-race build ## Run vet, race tests, and build

docker-build: ## Build the backend container image
	$(DOCKER) build -t $(IMAGE) .

docker-run-mock: docker-build ## Run the backend container in JIRA_MODE=mock
	$(DOCKER) run --rm -p $(PORT):8080 \
		-e JIRA_MODE=mock \
		-e CONFIG_PATH=/app/config.example.yaml \
		-e CORS_ALLOWED_ORIGIN="$(CORS_ALLOWED_ORIGIN)" \
		$(IMAGE)

clean: ## Remove build artifacts
	rm -rf bin coverage.out

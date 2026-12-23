.DEFAULT_GOAL := help

GO ?= go
BINARY := bin/server
DOCKER ?= docker
IMAGE ?= drakspire-api:local
PORT ?= 8080
CORS_ALLOWED_ORIGIN ?= http://localhost:4321,http://127.0.0.1:4321

.PHONY: help build run run-mock test test-race vet fmt doc doc-serve verify docker-build docker-run-mock clean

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

test-race: ## Run unit tests with race detector
	$(GO) test -v -race -count=1 ./...

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format Go source files
	gofmt -s -w .

doc: ## Print GoDoc documentation and examples for all packages
	@for pkg in ./cmd/server ./internal/api ./internal/config ./internal/engine ./internal/jira; do \
		echo "=== $$pkg ==="; \
		$(GO) doc -all -ex "$$pkg"; \
	done

doc-serve: ## Serve interactive HTML GoDoc locally (Go 1.25+)
	$(GO) doc -http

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

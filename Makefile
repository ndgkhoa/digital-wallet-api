GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0
COMMITLINT := go run github.com/conventionalcommit/commitlint@v0.13.0
LEFTHOOK := go run github.com/evilmartians/lefthook/v2@v2.3.3
VACUUM := go run github.com/daveshanley/vacuum@v0.43.2
OASDIFF := go run github.com/oasdiff/oasdiff@v1.46.0
SQLC := go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
SQUAWK := npx --yes squawk-cli@2.75.0
BRU := npx --yes @usebruno/cli@4.4.0
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE := digital-wallet-api:local
COMPOSE := docker compose -f deploy/compose.yaml
BASE_REF ?= origin/main

.DEFAULT_GOAL := help
.PHONY: help setup generate tidy lint lint-contracts lint-sql test test-short test-e2e vuln check binary image up down logs commitlint

help: ## Show the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-15s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Install the Git hooks
	$(LEFTHOOK) install

generate: ## Regenerate code from the OpenAPI document and the SQL queries
	go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
	$(SQLC) generate

tidy: ## Fail if go.mod or go.sum need tidying
	go mod tidy -diff

lint: ## Run Go linters and formatters
	$(GOLANGCI_LINT) run

lint-contracts: ## Lint the OpenAPI document and check it for breaking changes against BASE_REF
	$(VACUUM) lint --ruleset vacuum-ruleset.yaml --fail-severity warn api/openapi.yaml
	@if git cat-file -e $(BASE_REF):api/openapi.yaml 2>/dev/null; then \
		git show $(BASE_REF):api/openapi.yaml > .openapi-base.yaml; \
		$(OASDIFF) breaking --fail-on ERR .openapi-base.yaml api/openapi.yaml; status=$$?; \
		rm -f .openapi-base.yaml; exit $$status; \
	else echo "no api/openapi.yaml on $(BASE_REF); breaking check skipped"; fi

lint-sql: ## Lint migrations and check the generated queries are current
	$(SQUAWK) --config .squawk.toml migrations/*.sql
	$(SQLC) vet
	$(SQLC) diff

test: ## Run all tests with the race detector and coverage
	go test -race -timeout 10m -coverprofile=coverage.out -covermode=atomic ./...

test-short: ## Run tests that need no containers
	go test -short -race ./...

test-e2e: ## Run the Bruno collection against the stack started by make up
	cd bruno && $(BRU) run --env local --bail

vuln: ## Check dependencies for known vulnerabilities
	$(GOVULNCHECK) ./...

check: tidy lint test vuln ## Everything CI checks on Go code

binary: ## Compile bin/wallet
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/wallet ./cmd/wallet

image: ## Build the container image
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t $(IMAGE) .

up: image ## Start Postgres, migrate and serve
	$(COMPOSE) up -d --wait

down: ## Stop the stack and delete its data
	$(COMPOSE) down -v

logs: ## Follow the service logs
	$(COMPOSE) logs -f wallet

commitlint: ## Check a commit message from stdin
	$(COMMITLINT) lint --config .commitlint.yaml

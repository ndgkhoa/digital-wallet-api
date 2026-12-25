# Stop at any failure, even in a pipe, and delete half-made file targets.
SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DELETE_ON_ERROR:
# Warn on a misspelled variable; no implicit rules, every target is explicit.
MAKEFLAGS += --warn-undefined-variables --no-builtin-rules

GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := bin/golangci-lint-$(GOLANGCI_LINT_VERSION)
TOOL := go tool -modfile=tools/go.mod
NPX := npx --no --
NODE_DEPS := node_modules/.package-lock.json
SQUAWK := $(NPX) squawk
BRU := $(NPX) bru
SPECTRAL := $(NPX) spectral
COMMITLINT := $(NPX) commitlint
OASDIFF := docker run --rm -v "$(CURDIR):/repo" -w /repo tufin/oasdiff:v1.46.0
PROMETHEUS_IMAGE := prom/prometheus:v3
VERSION = $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
IMAGE := digital-wallet-api:local
COMPOSE := docker compose -f deploy/compose.yaml
# Computed once, so every line of a backup names the same file.
ifndef BACKUP
BACKUP := backups/wallet-$(shell date -u +%Y%m%dT%H%M%SZ).dump
endif
# Pull requests target develop, so local checks compare with it as CI does.
BASE_REF ?= origin/develop

.DEFAULT_GOAL := help
.PHONY: help setup certs generate generated tidy lint lint-tests lint-comments lint-declarations lint-contracts lint-alerts lint-sql test test-short test-e2e bruno seed load-up load vuln secrets secrets-all check binary image up up-observability test-upgrade chaos backup restore down logs commitlint

help: ## Show the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-15s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: $(GOLANGCI_LINT) $(NODE_DEPS) ## Install golangci-lint, the Node.js tools and the Git hooks
	$(TOOL) lefthook install

$(GOLANGCI_LINT):
	curl -sSfL https://golangci-lint.run/install.sh | sh -s -- -b bin $(GOLANGCI_LINT_VERSION)
	mv bin/golangci-lint $@
	ln -sf $(notdir $@) bin/golangci-lint

$(NODE_DEPS): package-lock.json
	npm ci --no-audit --no-fund

generate: ## Regenerate code from the OpenAPI document, the protos and the SQL queries
	$(TOOL) oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
	$(TOOL) buf generate
	$(TOOL) sqlc generate

tidy: ## Fail if go.mod or go.sum need tidying
	go mod tidy -diff
	cd tools && go mod tidy -diff

lint: $(GOLANGCI_LINT) ## Run Go linters and formatters
	$(GOLANGCI_LINT) run

lint-contracts: $(NODE_DEPS) ## Lint the OpenAPI document and the protos, and check both for breaking changes against BASE_REF
	$(TOOL) buf format --diff --exit-code
	$(TOOL) buf lint
	@if git cat-file -e $(BASE_REF):api/proto 2>/dev/null; then \
		$(TOOL) buf breaking --against '.git#ref=$(BASE_REF),subdir=api/proto'; \
	else echo "no api/proto on $(BASE_REF); buf breaking skipped"; fi
	$(SPECTRAL) lint --fail-severity warn api/openapi.yaml
	@if git cat-file -e $(BASE_REF):api/openapi.yaml 2>/dev/null; then \
		git show $(BASE_REF):api/openapi.yaml > .openapi-base.yaml; \
		$(OASDIFF) breaking --fail-on ERR --severity-levels api/oasdiff-levels.txt --err-ignore api/oasdiff-ignore.txt .openapi-base.yaml api/openapi.yaml; status=$$?; \
		rm -f .openapi-base.yaml; exit $$status; \
	else echo "no api/openapi.yaml on $(BASE_REF); breaking check skipped"; fi

TEST_FILES = $(shell find internal cmd -name '*_test.go' -not -path '*/gen/*')

lint-tests: ## Check the test conventions the Go linters cannot see
	@! grep -nE '^func Test[A-Za-z0-9]+_[A-Za-z0-9]+_' $(TEST_FILES) || { echo "test names are Test<Subject>_<Behaviour>, with one underscore"; exit 1; }
	@! grep -nE 'range (\[\]struct|map\[)' $(TEST_FILES) || { echo "name a table tests := []struct{...} and run each case with t.Run"; exit 1; }

COMMENT_FILES := '*.go' '*.sh' '*.yml' '*.yaml' '*.toml' Makefile deploy/Dockerfile .env.example .gitignore .dockerignore '*.txt' 'internal/*/queries.sql' \
	':!*/gen/*' ':!internal/*/store/*' ':!bruno/*' ':!api/openapi.yaml' ':!migrations/*' ':!*testdata*'

lint-comments: ## Check that every comment is one line of at most 80 characters
	@git ls-files -z $(COMMENT_FILES) | xargs -0 awk -f test/lint/comments.awk

lint-declarations: ## Check that no type, constant or variable follows a function
	@git ls-files -z '*.go' ':!*_test.go' ':!*/gen/*' ':!internal/*/store/*' | xargs -0 go run ./test/lint/declarations

generated: generate ## Fail if generated code is not up to date
	git diff --exit-code -- internal/httpapi/gen internal/grpcapi/gen 'internal/*/store'

lint-alerts: ## Check the Prometheus configuration and rules, and run the alert tests
	docker run --rm -v "$(CURDIR)/deploy/prometheus:/etc/prometheus:ro" -w /etc/prometheus --entrypoint promtool $(PROMETHEUS_IMAGE) check config prometheus.yml
	docker run --rm -v "$(CURDIR)/deploy/prometheus:/etc/prometheus:ro" -w /etc/prometheus --entrypoint promtool $(PROMETHEUS_IMAGE) test rules alerts_test.yml recording_test.yml

lint-sql: $(NODE_DEPS) ## Lint migrations and check the generated queries are current
	$(SQUAWK) --config .squawk.toml migrations/*.sql
	$(TOOL) sqlc diff

test: ## Run all tests with the race detector and coverage
	go test -race -shuffle=on -timeout 10m -coverpkg=./... -coverprofile=coverage.out -covermode=atomic ./...

test-short: ## Run tests that need no containers
	go test -short -race -shuffle=on ./...

BRUNO_FLAGS ?= --bail

test-e2e: seed ## Seed the stack started by make up and run the Bruno collection
	@$(MAKE) --no-print-directory bruno

bruno: $(NODE_DEPS) ## Run the Bruno collection against a running, seeded stack, with BRUNO_FLAGS
	# bru cannot call gRPC, nor what needs a gRPC payment; Go tests cover both.
	cd bruno && $(BRU) run --env local --exclude-tags=grpc,needs-grpc $(BRUNO_FLAGS)

vuln: ## Check dependencies for known vulnerabilities
	$(TOOL) govulncheck ./...

secrets: ## Scan the commits not yet on BASE_REF for secrets; the pre-commit hook scans what is staged
	$(TOOL) gitleaks git --no-banner --redact --log-opts="$(BASE_REF)..HEAD"

secrets-all: ## Scan every commit on every branch for secrets, as the nightly job does
	$(TOOL) gitleaks git --no-banner --redact --log-opts="--all"

check: tidy generated lint lint-tests lint-comments lint-declarations lint-sql test vuln secrets ## Everything CI checks except e2e and the contract diff

binary: ## Compile bin/wallet
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/wallet ./cmd/wallet

image: ## Build the container image
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t $(IMAGE) .

CERTS := deploy/certs/ca.pem

$(CERTS):
	go run ./cmd/wallet certs --out deploy/certs

certs: ## Write local gRPC certificates to deploy/certs, once
	@$(MAKE) --no-print-directory $(CERTS)

up: image $(CERTS) ## Start Postgres, migrate and serve
	$(COMPOSE) up -d --wait --build

seed: ## Create sample users in the stack started by make up
	$(COMPOSE) run --rm --no-deps wallet seed

LOAD := $(COMPOSE) -f deploy/compose.load.yaml
LOAD_CUSTOMERS ?= 1000
LOAD_DURATION ?= 10m
LOAD_SCENARIO ?= transfers
LOAD_RATE ?= 100

load-up: image $(CERTS) ## Start the stack for load tests and seed LOAD_CUSTOMERS customers
	$(LOAD) up -d --wait --build
	$(LOAD) run --rm --no-deps wallet seed --customers $(LOAD_CUSTOMERS)

load: ## Run test/load/LOAD_SCENARIO.js (transfers, spike, hot-account, funding) at LOAD_RATE transfers a second against make load-up
	k6 run -e CUSTOMERS=$(LOAD_CUSTOMERS) -e DURATION=$(LOAD_DURATION) -e RATE=$(LOAD_RATE) test/load/$(LOAD_SCENARIO).js

CHAOS_SECONDS ?= 600

PREVIOUS ?= $(shell git describe --tags --abbrev=0 --match 'v*' origin/main 2>/dev/null | sed 's/^v//')

test-upgrade: $(NODE_DEPS) $(CERTS) ## Upgrade from PREVIOUS (the last release) to this code; replaces the stack of make up
	test/upgrade/run.sh $(PREVIOUS)

chaos: image $(CERTS) ## Kill the service, the worker and Postgres and cut the bank under load for CHAOS_SECONDS, then check every invariant; replaces the stack of make up
	$(COMPOSE) -f deploy/compose.load.yaml -f deploy/compose.chaos.yaml down -v
	test/chaos/run.sh $(CHAOS_SECONDS)

up-observability: image $(CERTS) ## Start the stack with the collector, Prometheus, Tempo, Loki and Grafana on :3000
	OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4317 $(COMPOSE) --profile observability up -d --wait --build

backup: ## Dump the stack's database, with its owner and grants, to BACKUP (default backups/wallet-<UTC time>.dump)
	@mkdir -p $(dir $(BACKUP))
	$(COMPOSE) exec -T postgres pg_dump -U postgres --dbname wallet --create --format custom > $(BACKUP).partial
	@# Only a dump that finished gets the name restore takes.
	mv $(BACKUP).partial $(BACKUP)
	@echo $(BACKUP)

restore: ## Replace the stack's database with BACKUP, then check every balance with wallet verify
	@test -f "$(BACKUP)" || { echo "BACKUP=backups/<file>.dump is required"; exit 1; }
	@# Read the archive's table of contents before anything is dropped.
	$(COMPOSE) exec -T postgres pg_restore --list < $(BACKUP) > /dev/null
	$(COMPOSE) stop wallet worker
	$(COMPOSE) exec -T postgres dropdb -U postgres --force --if-exists wallet
	$(COMPOSE) exec -T postgres pg_restore -U postgres --dbname postgres --create --exit-on-error < $(BACKUP)
	$(COMPOSE) start wallet worker
	$(COMPOSE) run --rm --no-deps worker verify

down: ## Stop the stack and delete its data
	$(COMPOSE) --profile observability down -v

logs: ## Follow the service logs
	$(COMPOSE) logs -f wallet

commitlint: $(NODE_DEPS) ## Check a commit message from stdin
	$(COMMITLINT)

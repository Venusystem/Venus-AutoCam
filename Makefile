# Venus Guard developer targets. `make help` lists them.
SHELL := /bin/bash
GO ?= go
PG_BIN ?= /usr/lib/postgresql/16/bin
VERSION ?= 0.0.0-dev
STATICCHECK_VERSION ?= 2026.2.2
GOVULNCHECK_VERSION ?= v1.11.0
GOFILES = $(shell git ls-files '*.go')

.PHONY: help test test-integration lint fmt vet build windows web docker compose-config backup-test soak-selftest signmanifest-test ci

help: ## list targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-18s %s\n",$$1,$$2}'

test: ## unit tests with the race detector (DB integration tests skip without VENUS_TEST_DATABASE_URL)
	$(GO) test -race -count=1 ./...

test-integration: ## integration tests against an EXISTING isolated DB in VENUS_TEST_DATABASE_URL (starts nothing)
	@test -n "$$VENUS_TEST_DATABASE_URL" || { echo "VENUS_TEST_DATABASE_URL is not set (e.g. postgres://postgres:pw@localhost:5432/venus_test?sslmode=disable)"; exit 2; }
	$(GO) test -race -count=1 -covermode=atomic -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -n 1

fmt: ## rewrite Go files with gofmt
	gofmt -w $(GOFILES)

lint: ## gofmt check, go vet, staticcheck, govulncheck, shellcheck (if installed), web lint (if present)
	@out="$$(gofmt -l $(GOFILES))"; test -z "$$out" || { echo "gofmt needed:"; echo "$$out"; exit 1; }
	$(GO) vet ./...
	$(GO) run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...
	$(GO) run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...
	@if command -v shellcheck >/dev/null; then shellcheck scripts/*.sh deploy/backup/*.sh; else echo "shellcheck not installed; skipped"; fi
	@if [ -d web/node_modules ]; then cd web && npm run lint --if-present; fi

vet: ## go vet only
	$(GO) vet ./...

build: ## build all Go commands for the host
	$(GO) build ./...

windows: ## cross-compile bin/venus-agent.exe (+ .sha256)
	mkdir -p bin
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/venus-agent.exe ./cmd/agent
	cd bin && sha256sum venus-agent.exe > venus-agent.exe.sha256 && cat venus-agent.exe.sha256

web: ## npm ci + lint (if present) + production build of the web UI
	cd web && npm ci --no-audit --no-fund && npm run lint --if-present && npm run build

docker: ## build cloud, web and backup images
	docker build --build-arg VERSION=$(VERSION) -t localhost/venus-guard-cloud:$(VERSION) .
	docker build -t localhost/venus-guard-web:$(VERSION) web
	docker build -f deploy/backup/Dockerfile -t localhost/venus-guard-backup:$(VERSION) .

compose-config: ## validate compose.yaml with every profile (placeholder env)
	POSTGRES_PASSWORD=x VG_DOMAIN=guard.example.com ACME_EMAIL=ops@example.com \
	  docker compose --profile proxy --profile backup --profile setup config --quiet && echo "compose config OK"

backup-test: ## backup/restore round trip on a throw-away local cluster (port 5544)
	PG_BIN=$(PG_BIN) bash scripts/test-backup-restore.sh

soak-selftest: ## self-test of the soak sampler (not a soak)
	python3 scripts/soak/soak.py --self-test

signmanifest-test: ## tests for the update-manifest signer
	$(GO) test -count=1 ./scripts/signmanifest

ci: lint test web windows backup-test soak-selftest ## roughly what CI runs (needs all toolchains)

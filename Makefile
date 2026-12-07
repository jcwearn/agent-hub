GOLANGCI_VERSION := $(shell cat .golangci-lint-version)
IMAGE ?= ghcr.io/jcwearn/agent-hub

.PHONY: help
help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: web
web: ## Build the SPA into web/dist
	npm run build

.PHONY: build
build: web ## Build the binary, SPA embedded, into bin/
	CGO_ENABLED=0 go build -trimpath -o bin/agent-hub ./cmd/agent-hub

.PHONY: run
run: ## Run the controller on :8080 with auth off (needs DB_* set); pair with `npm run dev`
	INSECURE_NO_AUTH=true go run ./cmd/agent-hub controller

.PHONY: test
test: ## Run the Go tests with the race detector, then the SPA tests
	go test -race ./...
	npm test

.PHONY: lint
lint: ## Run golangci-lint at the pinned version, then the SPA's format, lint and typecheck
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_VERSION) run
	npm run format:check
	npm run lint
	npm run typecheck

.PHONY: image
image: ## Build the container image locally
	docker build -t $(IMAGE):dev .

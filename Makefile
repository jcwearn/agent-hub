GOLANGCI_VERSION := $(shell cat .golangci-lint-version)
# An installed golangci-lint at the pinned version (the session image has
# one), else build it.
GOLANGCI := $(if $(filter $(GOLANGCI_VERSION),$(shell golangci-lint version --short 2>/dev/null)),golangci-lint,go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_VERSION))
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
test: ## Run the Go tests with the race detector, then the SPA and agent-host tests
	go test -race ./...
	npm test
	npm test --prefix agent-host

.PHONY: lint
lint: ## Run golangci-lint at the pinned version, then format and lint (SPA and agent-host) and both typechecks
	$(GOLANGCI) run
	npm run format:check
	npm run lint
	npm run typecheck
	npm run typecheck --prefix agent-host

.PHONY: screenshots
screenshots: ## Screenshot every UI preview state at phone and desktop sizes into web/screenshots/ (STATES="a b" for some)
	node scripts/ui-screenshots.mjs

.PHONY: image
image: ## Build both container images locally
	docker build -t $(IMAGE):dev .
	docker build -t $(IMAGE)-session:dev agent-host

# Load local settings from .env (if present) and pass them to every recipe.
-include .env
export

BINARY  := aisles-api
PKG     := github.com/SporadicLemon/aisles-api
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
IMAGE   ?= $(BINARY):$(VERSION)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: build
build: ## Build both binaries into ./bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/$(BINARY)
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/aisles-admin ./cmd/aisles-admin

.PHONY: run
run: ## Run the API locally
	go run ./cmd/$(BINARY)

.PHONY: test
test: ## Run tests with the race detector
	go test -race -count=1 ./...

.PHONY: cover
cover: ## Run tests and write coverage report
	go test -race -count=1 -coverprofile=coverage.out -covermode=atomic ./...
	go tool cover -func=coverage.out | tail -1

.PHONY: lint
lint: ## Run golangci-lint
	golangci-lint run ./...

.PHONY: fmt
fmt: ## Format code
	golangci-lint fmt ./...

.PHONY: vuln
vuln: ## Scan dependencies for known vulnerabilities
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

.PHONY: tidy
tidy: ## Tidy and verify go.mod
	go mod tidy
	go mod verify

.PHONY: generate
generate: ## Regenerate typed SQL code with sqlc
	go tool sqlc generate

.PHONY: db-up
db-up: ## Start the local Postgres (PostGIS) on port 5433
	docker compose up -d --wait postgres

.PHONY: db-down
db-down: ## Stop the local Postgres
	docker compose down

.PHONY: migrate
migrate: ## Apply migrations to DATABASE_URL
	go run ./cmd/aisles-admin migrate

.PHONY: import
import: ## Import UK stores from OpenStreetMap into DATABASE_URL (takes a few minutes)
	go run ./cmd/aisles-admin import-stores

.PHONY: learn
learn: ## Learn layouts from uploaded trips in DATABASE_URL (what the nightly job runs)
	go run ./cmd/aisles-admin learn-layouts

.PHONY: sqlc-diff
sqlc-diff: ## Fail if the generated SQL code is stale
	go tool sqlc diff

.PHONY: swagger
swagger: ## Swagger UI for api/openapi.yaml on http://localhost:8081 (run the API with CORS_ALLOW_ORIGIN=http://localhost:8081)
	@echo "Swagger UI: http://localhost:8081  (the API needs CORS_ALLOW_ORIGIN=http://localhost:8081 make run)"
	docker run --rm -p 127.0.0.1:8081:8080 -e SWAGGER_JSON=/spec/openapi.yaml -v "$(CURDIR)/api:/spec:ro" swaggerapi/swagger-ui

.PHONY: check
check: tidy sqlc-diff lint test vuln ## Run everything CI runs

.PHONY: docker
docker: ## Build the Docker image
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .

.PHONY: clean
clean: ## Remove build artefacts
	rm -rf bin coverage.out

.PHONY: help up down reset dev run worker build test test-race test-integration lint vet tidy docs psql redis-cli migrate-new migrate-status observability load-test

help:           ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*## ' Makefile | awk 'BEGIN {FS = ":.*## "}; {printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2}'

up:             ## Start Postgres, Redis, S3 storage and Mailpit
	docker compose up -d --wait

down:           ## Stop all containers (data is kept)
	docker compose --profile app --profile observability down

reset:          ## Stop containers AND delete all local data
	docker compose --profile app --profile observability down -v

dev:            ## Run the API with live reload (air)
	air

run:            ## Run the API
	go run ./cmd/api

worker:         ## Run the standalone worker (use with EMBEDDED_WORKER=false)
	go run ./cmd/worker

build:          ## Build binaries into bin/
	go build -o bin/api ./cmd/api && go build -o bin/worker ./cmd/worker

test:           ## Unit tests
	go test ./...

test-race:      ## Unit tests with the race detector
	go test -race ./...

# testcontainers needs to find Colima's Docker socket.
test-integration: ## Integration tests against real Postgres + Redis containers
	DOCKER_HOST=$${DOCKER_HOST:-unix://$$HOME/.colima/default/docker.sock} \
	TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock \
	TESTCONTAINERS_RYUK_DISABLED=true \
	go test -race -tags=integration -count=1 ./tests/...

lint:           ## golangci-lint
	golangci-lint run ./...

vet:
	go vet ./...

tidy:
	go mod tidy

docs:           ## Regenerate Swagger docs (open http://localhost:8080/swagger/index.html)
	swag init -g cmd/api/main.go -o docs --parseInternal

psql:           ## SQL shell into the database
	docker compose exec postgres psql -U teamboard -d teamboard

redis-cli:      ## Redis shell
	docker compose exec redis redis-cli

migrate-new:    ## New SQL migration: make migrate-new name=add_labels
	goose -dir migrations create $(name) sql

migrate-status: ## Show which migrations are applied
	goose -dir migrations postgres "$$(grep ^DATABASE_URL .env | cut -d= -f2-)" status

observability:  ## Start Prometheus (9090), Grafana (3000) and Jaeger (16686)
	docker compose --profile observability up -d

load-test:      ## k6 load test (API must be running)
	k6 run loadtest/board.js

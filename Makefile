# sqlc vendors pg_query_go, which needs HAVE_STRCHRNUL defined to compile
# against the macOS SDK's libc (it redeclares strchrnul otherwise); harmless
# on Linux, so this is safe for CI too.
SQLC        := CGO_CFLAGS="-DHAVE_STRCHRNUL=1" go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.27.0
OAPI        := go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.4.1
GOLANGCI    := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2

.PHONY: generate build test lint up down migrate docker-build compose-up compose-down smoke

generate:
	$(SQLC) generate
	$(OAPI) --config=api/oapi-codegen.yaml api/openapi.yaml

build:
	go build -o bin/sbx ./cmd/api

test:
	go test ./... -race -count=1 -p 1

lint:
	$(GOLANGCI) run

up: compose-up

down: compose-down

migrate:
	go run ./cmd/api migrate up

docker-build:
	docker build -t sbx:local .

compose-up:
	docker compose up -d --build
	@echo "waiting for api to report healthy..."
	@for i in $$(seq 1 90); do \
		out=$$(docker compose ps -a --format '{{.State}} {{.Health}}' api 2>/dev/null); \
		state=$$(echo "$$out" | awk '{print $$1}'); \
		health=$$(echo "$$out" | awk '{print $$2}'); \
		if [ "$$health" = "healthy" ]; then echo "api is healthy"; exit 0; fi; \
		if [ "$$state" = "exited" ] || [ "$$state" = "dead" ]; then \
			echo "api container is $$state instead of becoming healthy" >&2; \
			docker compose logs --tail=100 api >&2; \
			exit 1; \
		fi; \
		sleep 2; \
	done; \
	echo "timed out waiting for api to become healthy" >&2; \
	docker compose ps -a >&2; \
	docker compose logs --tail=100 api >&2; \
	exit 1

compose-down:
	docker compose down -v

smoke:
	curl -fsS localhost:8080/healthz && echo && curl -fsS localhost:8080/readyz && echo

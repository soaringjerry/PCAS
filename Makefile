.PHONY: fmt fmt-check lint test test-integration build build-ops check

fmt:
	gofmt -w cmd internal

fmt-check:
	@test -z "$$(gofmt -l cmd internal)" || (gofmt -l cmd internal; exit 1)

lint:
	go vet ./cmd/... ./internal/...

test:
	go test -race -timeout 30m ./cmd/... ./internal/...

test-integration:
	@test -n "$$PCAS_TEST_DATABASE_URL" || (echo 'PCAS_TEST_DATABASE_URL is required'; exit 1)
	go test -race -count=1 -timeout 30m ./internal/postgres

build:
	go build -trimpath -o bin/pcas ./cmd/pcas

build-ops:
	go build -trimpath -o bin/pcas-ops ./cmd/pcas-ops

check: fmt-check lint test build build-ops

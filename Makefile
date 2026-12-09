BINARY      := bin/bookly
TEST_DB_URL ?= postgres://bookly:bookly@localhost:5432/bookly_test?sslmode=disable

.PHONY: help build run migrate migrate-down migrate-status db-up db-down fmt vet test test-integration check clean

help:
	@echo "build             Build the binary into $(BINARY)"
	@echo "run               Run the server (reads .env)"
	@echo "migrate           Apply pending migrations"
	@echo "migrate-down      Roll back the latest migration"
	@echo "migrate-status    Show migration status"
	@echo "db-up / db-down   Start / stop the local PostgreSQL container"
	@echo "fmt vet           Format and vet the code"
	@echo "test              Run unit tests"
	@echo "test-integration  Run all tests including PostgreSQL integration tests"
	@echo "check             fmt + vet + all tests"

build:
	go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/bookly

run:
	go run ./cmd/bookly serve

migrate:
	go run ./cmd/bookly migrate up

migrate-down:
	go run ./cmd/bookly migrate down

migrate-status:
	go run ./cmd/bookly migrate status

db-up:
	docker compose up -d --wait postgres

db-down:
	docker compose down

fmt:
	gofmt -w cmd internal migrations web

vet:
	go vet ./...

test:
	go test ./...

test-integration:
	BOOKLY_TEST_DATABASE_URL="$(TEST_DB_URL)" go test -p 1 -count=1 ./...

check: fmt vet test-integration

clean:
	rm -rf bin

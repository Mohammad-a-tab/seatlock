.PHONY: test test-race test-integration cover build run load-test tidy migrate-up

# Run all unit tests
test:
	go test ./... -v

# Run tests with the race detector enabled (critical from phase 2 onward,
# where concurrent seat-locking correctness is the whole point).
test-race:
	go test ./... -race -v

# Run the end-to-end integration tests (real HTTP requests against an
# in-process server, including the concurrency proof).
test-integration:
	go test ./test/integration/... -race -v

# Generate an HTML coverage report at coverage.html
cover:
	go test ./... -coverprofile=coverage.out
	go tool cover -html=coverage.out -o coverage.html

build:
	go build -o bin/seatlock ./cmd/api

run: build
	./bin/seatlock

# Hammer a already-running instance (run `make run` in another terminal
# first, or `docker compose -f deploy/docker-compose.yml up`) to prove no
# double-booking over a real network connection.
load-test:
	go run ./test/load -addr http://localhost:8080 -event demo-event -contenders 200

# Apply the SQL schema to a Postgres instance pointed to by DATABASE_URL,
# e.g. postgres://seatlock:seatlock@localhost:5432/seatlock?sslmode=disable
migrate-up:
	psql "$$DATABASE_URL" -f deploy/migrations/0001_init.sql

tidy:
	go mod tidy

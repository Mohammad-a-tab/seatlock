# SeatLock

A concurrency-safe ticket reservation system, built in Go, designed to
demonstrate professional-level Go concepts — not another CRUD app.

**The problem:** when an event goes on sale, thousands of users try to
reserve the same limited seats at once. SeatLock guarantees no seat is
ever double-booked, automatically releases seats that are held-but-unpaid
after a timeout, survives traffic spikes without falling over, and makes
checkout requests safe to retry.

No seat gets sold twice — even under thousands of concurrent requests.
`go test -race` and an end-to-end HTTP load test both prove it.

## Status: all 8 phases complete

- [x] **Phase 1 — Domain core.** `Seat` / `Event` / `Order` entities and
      their state machines (`internal/domain`), driven by an explicit,
      exhaustively-tested transition table. No HTTP, no database, no
      concurrency primitives — pure business rules.
- [x] **Phase 2 — Concurrency-safe seat locking.** `LockManager` interface
      + an in-memory, per-seat-mutex implementation (`internal/locking`),
      proven correct under concurrent load with `go test -race`.
      Persistence sits behind an `EventStore` interface so storage backends
      are swappable without touching this package.
- [x] **Phase 3 — Expiry worker.** A background goroutine
      (`internal/expiry`) scans for holds past their TTL and releases them,
      with graceful shutdown via `context` cancellation.
- [x] **Phase 4 — Traffic shaping.** A token-bucket rate limiter and a
      channel-based waiting-room admission gate (`internal/queue`) for
      handling the burst right when an event goes on sale.
- [x] **Phase 5 — HTTP API.** REST endpoints (`internal/transport/http`)
      with structured logging, panic recovery, rate limiting, and
      idempotency-key support, backed by an orchestration layer
      (`internal/reservation`) that ties everything together.
- [x] **Phase 6 — Postgres persistence.** `internal/storage/postgres`
      implements the exact same `EventStore`/`OrderStore` interfaces as the
      in-memory versions — swapping backends is a one-line change in
      `cmd/api/main.go`.
- [x] **Phase 7 — Observability.** Structured JSON logging (`log/slog`),
      a dependency-free Prometheus-format metrics endpoint
      (`internal/platform/metrics`), and env-var configuration
      (`internal/platform/config`).
- [x] **Phase 8 — Proof under load.** An in-process end-to-end integration
      test (`test/integration`) and a standalone CLI load-testing tool
      (`test/load`) that hammers a *running* instance over real HTTP and
      asserts exactly one winner per seat.

## Architecture

```
Client → API Gateway (rate limit + waiting room) → Reservation Service
                                                          │
                                          ┌───────────────┼───────────────┐
                                          ▼               ▼               ▼
                                   Seat Lock Manager   Payment       Order Store
                                   (per-seat mutex)    (mock)        (mem/Postgres)
                                          │
                                          ▼
                                   EventStore (mem/Postgres)
                                          ▲
                                          │
                                   Expiry Worker (background goroutine)
```

- **`internal/domain`** — pure business logic, zero external dependencies.
  Not concurrency-safe on purpose: concurrency is layered on top in
  `internal/locking`, keeping "what transitions are valid" separate from
  "how do we guarantee only one caller wins a race".
- **`internal/locking`** — `LockManager` + `EventStore` interfaces. The
  in-memory implementation uses **one `sync.Mutex` per seat**, not a
  global lock, so unrelated seats never block each other.
- **`internal/expiry`** — background worker that reclaims timed-out holds.
- **`internal/queue`** — token-bucket rate limiting + waiting-room
  admission control for traffic bursts.
- **`internal/reservation`** — orchestrates the full checkout flow (lock →
  confirm → pay → or cancel/expire), with rollback on partial failure and
  idempotent order creation.
- **`internal/payment`** — `Processor` interface + a mock implementation.
- **`internal/transport/http`** — REST API using the standard library's
  Go 1.22+ `http.ServeMux` (no third-party router needed).
- **`internal/storage/memory`** and **`internal/storage/postgres`** — two
  interchangeable implementations of the same storage interfaces. The
  Postgres implementation requires `github.com/jackc/pgx/v5` (see
  "Dependencies" below).
- **`internal/platform`** — logging, metrics, and config, all built on the
  standard library only.

See [`docs/architecture.md`](docs/architecture.md) for the full design
rationale, including answers to "why per-seat mutexes instead of one
global lock", "why an explicit transition table", and "why does an order
have its own state machine separate from seats".

## Seat state machine

```
Available → Locked → Reserved → Paid
              │           │
              ▼           ▼
           Expired    Available (payment failed / cancelled)
              │
              ▼
          Available
```

## Running it

### In-memory (no database required)

```bash
go mod tidy      # only needed once, to resolve the pgx dependency
make run
```

The service starts on `:8080` and seeds a 100-seat demo event
(`demo-event`) automatically.

### With Postgres

```bash
cd deploy
docker compose up --build
```

This starts Postgres (with the schema in `deploy/migrations/0001_init.sql`
auto-applied on first boot) and the service, wired together via
`DATABASE_URL`.

### Try it

```bash
# See available seats
curl http://localhost:8080/events/demo-event/seats

# Create an order (locks the seat)
curl -X POST http://localhost:8080/events/demo-event/orders \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: my-unique-key-1" \
  -d '{"user_id":"user-1","seat_ids":["demo-event-A1"]}'

# Confirm, then pay (replace ORDER_ID with the id from the response above)
curl -X POST http://localhost:8080/orders/ORDER_ID/confirm
curl -X POST http://localhost:8080/orders/ORDER_ID/pay
```

## Testing

```bash
make test              # all unit tests
make test-race         # with the race detector (the important one)
make test-integration  # end-to-end HTTP tests, including the concurrency proof
make load-test         # CLI tool that hammers a *running* instance over real HTTP
make cover             # HTML coverage report
```

The single most important test in this repo is the concurrency proof: 200
goroutines (or, in `test/load`, 200 real HTTP clients) race to lock/buy
the *same* seat simultaneously, and the tests assert **exactly one**
succeeds. See `internal/locking/manager_test.go` and
`test/integration/api_test.go`.

## Dependencies

The project is stdlib-only through phases 1-5 and 7-8 (routing, JSON,
logging, metrics — all standard library, no third-party router or
metrics client). The **only** external dependency is
`github.com/jackc/pgx/v5`, needed solely for phase 6's Postgres backend.
Run `go mod tidy` once (with network access) to resolve it; the in-memory
backend needs no dependencies at all and runs with `go run ./cmd/api`
out of the box.

## Requirements

- Go 1.22+
- Docker + Docker Compose (optional, for the Postgres setup)

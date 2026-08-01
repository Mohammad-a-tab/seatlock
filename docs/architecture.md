# Architecture Notes

## Why a separate domain layer with no concurrency primitives?

`internal/domain` models seats, events, and orders as plain Go structs with
methods that enforce valid state transitions. It deliberately has:

- No mutexes, no channels, no goroutines
- No dependency on HTTP, databases, or Redis

This is a Clean/Hexagonal Architecture choice: the domain answers "is this
transition allowed", and a separate layer (`internal/locking`, coming in
Phase 2) answers "how do we guarantee only one concurrent caller can act on
a given seat". Keeping these concerns apart means:

1. The state machine can be unit-tested exhaustively and fast, without
   spinning up goroutines or dealing with timing flakiness.
2. The concurrency strategy can change (in-memory mutex today, Redis-backed
   distributed lock tomorrow, for horizontal scaling across multiple
   service instances) without touching a single line of business logic.

## Why an explicit transition table instead of scattered `if` checks?

`state.go` encodes every legal `SeatState` transition in one map
(`transitionTable`). Alternatives considered:

- **Scattered guard clauses** inside each method (`if s.State != X { return
  err }`) — works, but the full set of legal transitions is only visible by
  reading every method. Easy to introduce an inconsistency (e.g. allowing
  `Paid -> Locked` by accident in one method but not enforcing it elsewhere).
- **A table** — the full state machine is visible and auditable in one
  place, and `TestSeat_AllTransitions` in `domain_test.go` exhaustively
  checks every `(from, to)` pair against the intended design. Any future
  change to the table is forced to update that test consciously.

## Why does `Seat.Expire()` go through an intermediate `Expired` state
instead of jumping straight back to `Available`?

So that "this hold timed out" is distinguishable from a normal user-initiated
release, both for auditability (logs/metrics can count expirations
specifically) and so Phase 3's expiry worker has a clean place to hook in
side effects (e.g. emitting a metric, notifying the user their hold lapsed)
before the seat re-enters the available pool.

## Why does `Order` have its own state machine separate from `Seat`?

An order can span multiple seats. The order's state answers "did this
checkout attempt succeed" as a single unit, while each seat's state answers
"what is true about this specific seat right now". They're driven in
lockstep by the reservation service (Phase 2+), but keeping them as separate
state machines avoids conflating "all seats in this order are Reserved" with
"the order itself is Confirmed" — which matters once we need idempotent
retries and partial-failure handling (e.g. 2 of 3 seats locked successfully,
what happens to the order?).

## Open questions for later phases

- **Phase 2:** should the in-memory `LockManager` use one `sync.Mutex` per
  seat, or a sharded lock table? A single global mutex would serialize all
  seat operations across an event, which defeats the purpose.
- **Phase 4:** waiting-room admission — token bucket per event vs. global.
- **Phase 6:** the seat-lock-then-write-order sequence needs to be atomic
  from the caller's point of view; decide between DB transactions vs.
  optimistic concurrency (version column) once Postgres is introduced.

## Phase 3+: further design decisions

### Why does the expiry worker poll instead of using per-seat timers?

An alternative would be a `time.AfterFunc` per locked seat. Rejected
because: (a) it scales the number of live timers with the number of
concurrent holds, which is fine at small scale but adds bookkeeping
complexity for cancellation (a timer must be cancelled if the user
confirms/releases before it fires); (b) a periodic scan is trivially
resilient to a service restart -- there's no in-memory timer state to
lose, the next scan just picks up any seat whose `expires_at` has already
passed. The tradeoff is worst-case latency: a hold can outlive its TTL by
up to one scan interval. That's an acceptable tradeoff for a checkout hold
measured in minutes.

### Why is `ExpireSeat` a separate LockManager method from `ReleaseSeat`?

`ReleaseSeat` is scoped to a specific holder (a user releasing their own
hold) and enforces ownership. `ExpireSeat` is a system action taken by the
background worker on behalf of no particular user -- it must succeed even
though the worker doesn't know or care who was holding the seat. Keeping
them separate makes the ownership check in `ReleaseSeat` unconditional
and easy to reason about, rather than adding a "skip the ownership check
if this special sentinel holder ID is passed" escape hatch.

### Why a waiting room *and* a rate limiter -- isn't that redundant?

They solve different problems. `PerKeyLimiter` protects against a single
client hammering the API (abuse, buggy retry loops) with a steady-state
budget per key. `WaitingRoom` protects the *service as a whole* from a
legitimate, brief burst -- thousands of different users all hitting
"buy" within the same second when a popular event goes on sale. A rate
limiter alone wouldn't help there (every client is within their own
budget); a waiting room caps total concurrent in-flight work regardless
of who it's coming from.

### Why does `CreateOrder` roll back on partial lock failure instead of using a saga/compensation framework?

At this scale (locking a handful of seats per order) a synchronous
"release everything locked so far" loop is simpler and has no more
failure modes than a general saga framework would, while avoiding an
extra dependency and abstraction layer. If orders routinely spanned many
seats across many services, a saga pattern would earn its complexity;
here it wouldn't.

### Why does `internal/reservation` define its own `OrderStore` interface instead of extending `locking.EventStore`?

Seats and orders have different lifecycles and different owners
conceptually (locking owns seat concurrency; reservation owns the
checkout use case). Merging them into one interface would force every
`EventStore` implementation to also know about orders, coupling two
things that should be independently swappable -- e.g. you might want
seats in Postgres but orders in a separate service one day.

### Why is Postgres integration behind `DATABASE_URL` being empty/non-empty, rather than a more general plugin system?

Two backends is exactly the number that justifies an interface and not
one more layer of abstraction. If a third backend (e.g. DynamoDB) were
needed, `buildStorage` in `cmd/api/main.go` is the single, obvious place
to add a third branch -- no premature plugin registry was built for a
need that doesn't exist yet.

### Known simplifications (explicitly out of scope for a portfolio project)

- `locking.EventStore`'s methods don't thread `context.Context` through to
  the Postgres queries (they use `context.Background()`); a production
  system would extend the interface to accept a context end-to-end from
  the HTTP handler down, for request cancellation and tracing.
- The payment flow is mocked; there's no webhook/async confirmation flow,
  which a real payment provider would require.
- `internal/reservation.Service.GetOrder` lazily expires an order on read
  rather than via a dedicated background worker (unlike seats, which are
  actively reclaimed by `internal/expiry`) -- acceptable because an
  order's seats are already the source of truth for whether a hold is
  still valid.

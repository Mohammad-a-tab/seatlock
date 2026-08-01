-- Phase 6: schema backing internal/storage/postgres, implementing the
-- same locking.EventStore and reservation.OrderStore interfaces that
-- internal/storage/memory implements.

CREATE TABLE IF NOT EXISTS seats (
    id          TEXT PRIMARY KEY,
    event_id    TEXT NOT NULL,
    label       TEXT NOT NULL,
    state       TEXT NOT NULL DEFAULT 'available',
    holder_id   TEXT NOT NULL DEFAULT '',
    locked_at   TIMESTAMPTZ,
    expires_at  TIMESTAMPTZ,

    CONSTRAINT seats_state_check CHECK (
        state IN ('available', 'locked', 'reserved', 'paid', 'expired')
    )
);

-- Speeds up the expiry worker's "find every locked seat" scan
-- (locking.EventStore.ListLockedSeats) and the seat-map query
-- (ListSeatsByEvent).
CREATE INDEX IF NOT EXISTS idx_seats_state ON seats (state);
CREATE INDEX IF NOT EXISTS idx_seats_event_id ON seats (event_id);

CREATE TABLE IF NOT EXISTS orders (
    id              TEXT PRIMARY KEY,
    event_id        TEXT NOT NULL,
    user_id         TEXT NOT NULL,
    seat_ids        JSONB NOT NULL,       -- ["e1-A1", "e1-A2"]
    state           TEXT NOT NULL DEFAULT 'pending',
    idempotency_key TEXT UNIQUE,          -- enforces idempotency at the DB level too
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL,

    CONSTRAINT orders_state_check CHECK (
        state IN ('pending', 'confirmed', 'paid', 'cancelled', 'expired')
    )
);

CREATE INDEX IF NOT EXISTS idx_orders_idempotency_key ON orders (idempotency_key);

CREATE TABLE IF NOT EXISTS events (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    venue      TEXT NOT NULL,
    starts_at  TIMESTAMPTZ NOT NULL
);

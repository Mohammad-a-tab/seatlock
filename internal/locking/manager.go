package locking

import (
	"errors"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
)

// ErrSeatNotFound is returned by an EventStore implementation when the
// requested seat doesn't exist.
var ErrSeatNotFound = errors.New("seat not found")

// EventStore is the persistence dependency of the locking layer. It is
// intentionally minimal: fetch a seat, save a seat.
//
// This interface exists so the concurrency-safety guarantees of
// LockManager are decoupled from *where* seat data actually lives.
// Phase 2 ships only an in-memory implementation (internal/storage/memory)
// so we can write fast, deterministic concurrency tests. Phase 6 will add
// a Postgres-backed implementation of this exact same interface
// (internal/storage/postgres) — at that point only the wiring in
// cmd/api/main.go changes; LockManager, its tests, and all business logic
// stay untouched. That's the point of depending on an interface here
// instead of a concrete in-memory map.
type EventStore interface {
	GetSeat(eventID, seatID string) (*domain.Seat, error)
	SaveSeat(seat *domain.Seat) error

	// ListLockedSeats returns every seat currently in the Locked state,
	// across all events. Used by the expiry worker (internal/expiry) to
	// find holds whose TTL has elapsed. Translates naturally to a SQL
	// query in the Postgres implementation:
	// SELECT * FROM seats WHERE state = 'locked'.
	ListLockedSeats() ([]*domain.Seat, error)

	// ListSeatsByEvent returns every seat belonging to eventID. Used by
	// the HTTP layer to render seat maps / availability.
	ListSeatsByEvent(eventID string) ([]*domain.Seat, error)
}

// LockManager is the concurrency-safe gateway to seat state transitions.
// Every method here must guarantee that, under concurrent calls for the
// SAME seat, exactly one caller wins any given transition and the rest
// receive a well-defined error — never a corrupted or double-applied
// state change.
//
// Calls for DIFFERENT seats must not block one another; serializing all
// seat operations behind a single global lock would defeat the purpose
// of this layer (see InMemoryLockManager for how per-seat locking avoids
// that).
type LockManager interface {
	// LockSeat places a temporary hold on seatID for holderID, valid for
	// ttl. Fails if the seat isn't Available.
	LockSeat(eventID, seatID, holderID string, ttl time.Duration) error

	// ConfirmSeat moves a seat the caller holds from Locked to Reserved.
	ConfirmSeat(eventID, seatID, holderID string) error

	// ReleaseSeat gives up a hold/reservation, returning the seat to
	// Available.
	ReleaseSeat(eventID, seatID, holderID string) error

	// MarkPaid finalizes the sale of a Reserved seat.
	MarkPaid(eventID, seatID, holderID string) error

	// ExpireSeat forcibly transitions a Locked seat whose TTL has elapsed
	// into Expired and then back to Available. Unlike ReleaseSeat, this is
	// NOT scoped to a specific holder -- it's a system-initiated action
	// taken by the expiry worker (internal/expiry), not a user request.
	ExpireSeat(eventID, seatID string) error
}

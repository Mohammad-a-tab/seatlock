package domain

import (
	"errors"
	"time"
)

var (
	// ErrSeatNotLocked is returned when an operation that requires a lock
	// (confirm, release) is attempted on a seat that isn't locked.
	ErrSeatNotLocked = errors.New("seat is not locked")

	// ErrLockOwnerMismatch is returned when someone other than the holder
	// of the lock tries to confirm/release it.
	ErrLockOwnerMismatch = errors.New("seat is locked by a different holder")

	// ErrSeatNotReserved is returned when MarkPaid is called on a seat that
	// hasn't gone through Reserved yet.
	ErrSeatNotReserved = errors.New("seat is not reserved")
)

// Seat is the core domain entity representing a single seat of an Event.
//
// Seat itself is intentionally NOT concurrency-safe (no internal mutex).
// This is a deliberate design choice: the domain layer models *what*
// transitions are valid, while the locking layer (internal/locking) is
// responsible for *guaranteeing* that only one caller can act on a given
// seat at a time (e.g. via a per-seat mutex or a distributed lock in
// Redis). Mixing those two concerns in one struct would make the state
// machine harder to unit test and harder to reason about independent of
// the concurrency strategy in use.
type Seat struct {
	ID      string
	EventID string
	Label   string // e.g. "A12" (row A, seat 12)

	State SeatState

	// HolderID identifies who currently holds the lock/reservation on this
	// seat (a user ID). Empty when the seat is Available.
	HolderID string

	// LockedAt / ExpiresAt describe the current hold window. Both are zero
	// when the seat is not in the Locked state.
	LockedAt  time.Time
	ExpiresAt time.Time
}

// NewSeat creates a fresh, available seat.
func NewSeat(id, eventID, label string) *Seat {
	return &Seat{
		ID:      id,
		EventID: eventID,
		Label:   label,
		State:   SeatAvailable,
	}
}

// Lock attempts to place a temporary hold on the seat for holderID, valid
// until now+ttl. It only succeeds if the seat is currently Available.
func (s *Seat) Lock(holderID string, ttl time.Duration, now time.Time) error {
	if !CanTransition(s.State, SeatLocked) {
		return &ErrInvalidTransition{From: s.State, To: SeatLocked}
	}
	s.State = SeatLocked
	s.HolderID = holderID
	s.LockedAt = now
	s.ExpiresAt = now.Add(ttl)
	return nil
}

// Confirm moves a Locked seat into Reserved (i.e. checkout has been
// confirmed / an order created), on behalf of holderID.
func (s *Seat) Confirm(holderID string) error {
	if s.State != SeatLocked {
		return ErrSeatNotLocked
	}
	if s.HolderID != holderID {
		return ErrLockOwnerMismatch
	}
	if !CanTransition(s.State, SeatReserved) {
		return &ErrInvalidTransition{From: s.State, To: SeatReserved}
	}
	s.State = SeatReserved
	return nil
}

// Release gives up the hold/reservation on the seat on behalf of holderID
// and returns it to Available. Valid from Locked or Reserved.
func (s *Seat) Release(holderID string) error {
	if s.HolderID != holderID {
		return ErrLockOwnerMismatch
	}
	if !CanTransition(s.State, SeatAvailable) {
		return &ErrInvalidTransition{From: s.State, To: SeatAvailable}
	}
	s.State = SeatAvailable
	s.HolderID = ""
	s.LockedAt = time.Time{}
	s.ExpiresAt = time.Time{}
	return nil
}

// MarkPaid finalizes the sale. Valid only from Reserved.
func (s *Seat) MarkPaid(holderID string) error {
	if s.State != SeatReserved {
		return ErrSeatNotReserved
	}
	if s.HolderID != holderID {
		return ErrLockOwnerMismatch
	}
	if !CanTransition(s.State, SeatPaid) {
		return &ErrInvalidTransition{From: s.State, To: SeatPaid}
	}
	s.State = SeatPaid
	return nil
}

// IsExpired reports whether a Locked seat's hold has passed its TTL as of
// `now`. It does not mutate state -- that's the expiry worker's job (see
// internal/expiry), which calls Expire() once it decides to act.
func (s *Seat) IsExpired(now time.Time) bool {
	return s.State == SeatLocked && !s.ExpiresAt.IsZero() && now.After(s.ExpiresAt)
}

// Expire transitions a timed-out Locked seat into Expired. Intended to be
// called by the background expiry worker, not by end-user request paths.
func (s *Seat) Expire() error {
	if !CanTransition(s.State, SeatExpired) {
		return &ErrInvalidTransition{From: s.State, To: SeatExpired}
	}
	s.State = SeatExpired
	return nil
}

// ReleaseFromExpired returns an Expired seat to the Available pool. Kept
// as a distinct step from Expire() so the worker can, if needed, do
// bookkeeping (metrics, logs) between "this hold timed out" and "this seat
// is available again".
func (s *Seat) ReleaseFromExpired() error {
	if !CanTransition(s.State, SeatAvailable) {
		return &ErrInvalidTransition{From: s.State, To: SeatAvailable}
	}
	s.State = SeatAvailable
	s.HolderID = ""
	s.LockedAt = time.Time{}
	s.ExpiresAt = time.Time{}
	return nil
}

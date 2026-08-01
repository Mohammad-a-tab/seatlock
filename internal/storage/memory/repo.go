// Package memory provides an in-memory implementation of the
// locking.EventStore interface.
//
// This is NOT a stand-in used to fake business logic — it is a real
// implementation of a real interface, used deliberately in phases 2-5 so
// the concurrency and API layers can be built and tested fast, without a
// database dependency. When internal/storage/postgres is added in phase 6,
// it will implement the exact same locking.EventStore interface, and
// swapping it in is a one-line change in cmd/api/main.go's dependency
// wiring — nothing in internal/locking, internal/reservation, or
// internal/domain needs to change.
package memory

import (
	"fmt"
	"sync"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
)

// EventStore is a concurrency-safe, in-memory implementation of
// locking.EventStore. It stores seats keyed by (eventID, seatID) behind a
// sync.RWMutex.
//
// Note on the concurrency split with InMemoryLockManager: this store's
// RWMutex only ever protects the *map's* internal structure (so
// concurrent Get/Save calls for DIFFERENT seats don't corrupt the map
// itself). It is NOT what makes seat state transitions safe — that
// guarantee comes from InMemoryLockManager's per-seat mutex, which is
// held for the entire fetch-validate-mutate-save sequence. This store
// would still be safe to use directly, but doing so without going
// through a LockManager would reintroduce the read-modify-write race the
// whole locking package exists to prevent.
type EventStore struct {
	mu    sync.RWMutex
	seats map[string]*domain.Seat // key: eventID+"|"+seatID
}

// NewEventStore creates an empty store.
func NewEventStore() *EventStore {
	return &EventStore{seats: make(map[string]*domain.Seat)}
}

func key(eventID, seatID string) string {
	return eventID + "|" + seatID
}

// SeedEvent loads every seat of an already-constructed domain.Event into
// the store. Used at startup (and in tests) to populate seat data; the
// Postgres-backed store in phase 6 will instead load rows via SQL.
func (s *EventStore) SeedEvent(ev *domain.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for seatID, seat := range ev.Seats {
		s.seats[key(ev.ID, seatID)] = seat
	}
}

// GetSeat implements locking.EventStore.
func (s *EventStore) GetSeat(eventID, seatID string) (*domain.Seat, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	seat, ok := s.seats[key(eventID, seatID)]
	if !ok {
		return nil, fmt.Errorf("%w: event=%s seat=%s", locking.ErrSeatNotFound, eventID, seatID)
	}
	return seat, nil
}

// SaveSeat implements locking.EventStore.
func (s *EventStore) SaveSeat(seat *domain.Seat) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.seats[key(seat.EventID, seat.ID)] = seat
	return nil
}

// ListLockedSeats implements locking.EventStore.
func (s *EventStore) ListLockedSeats() ([]*domain.Seat, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var locked []*domain.Seat
	for _, seat := range s.seats {
		if seat.State == domain.SeatLocked {
			locked = append(locked, seat)
		}
	}
	return locked, nil
}

// ListSeatsByEvent implements locking.EventStore.
func (s *EventStore) ListSeatsByEvent(eventID string) ([]*domain.Seat, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var seats []*domain.Seat
	for _, seat := range s.seats {
		if seat.EventID == eventID {
			seats = append(seats, seat)
		}
	}
	return seats, nil
}

var _ locking.EventStore = (*EventStore)(nil) // compile-time interface check

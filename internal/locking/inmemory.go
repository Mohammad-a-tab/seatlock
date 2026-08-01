package locking

import (
	"sync"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
)

// InMemoryLockManager implements LockManager using one sync.Mutex per
// (eventID, seatID) pair, held for the duration of a single
// fetch-validate-mutate-save sequence.
//
// Design choice: per-seat locking, NOT a single global mutex.
//
//	A global mutex would make LockSeat/ConfirmSeat/etc. on seat A block
//	behind an unrelated operation on seat Z of a different event, even
//	though the two share no state. Under a real traffic spike (thousands
//	of users hitting different seats of the same event simultaneously),
//	that would serialize the entire service and defeat the point of this
//	layer. Per-seat mutexes let unrelated seats be locked/confirmed/
//	released fully in parallel, while still giving perfect mutual
//	exclusion for concurrent operations on the SAME seat.
//
// The mutex table itself (which seat maps to which *sync.Mutex) is a
// sync.Map because it's accessed by many goroutines concurrently and
// entries are created lazily/rarely compared to how often they're read —
// exactly the read-heavy, disjoint-key access pattern sync.Map is
// designed for (a plain map + RWMutex here would work too, but sync.Map
// avoids contention on a single lock just to hand out per-seat locks).
type InMemoryLockManager struct {
	store EventStore
	locks sync.Map // key: eventID+"|"+seatID -> *sync.Mutex
}

// NewInMemoryLockManager builds a LockManager backed by the given store.
func NewInMemoryLockManager(store EventStore) *InMemoryLockManager {
	return &InMemoryLockManager{store: store}
}

func (m *InMemoryLockManager) mutexFor(eventID, seatID string) *sync.Mutex {
	key := eventID + "|" + seatID
	actual, _ := m.locks.LoadOrStore(key, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// LockSeat implements LockManager.
func (m *InMemoryLockManager) LockSeat(eventID, seatID, holderID string, ttl time.Duration) error {
	mu := m.mutexFor(eventID, seatID)
	mu.Lock()
	defer mu.Unlock()

	seat, err := m.store.GetSeat(eventID, seatID)
	if err != nil {
		return err
	}

	if err := seat.Lock(holderID, ttl, time.Now()); err != nil {
		return err
	}

	return m.store.SaveSeat(seat)
}

// ConfirmSeat implements LockManager.
func (m *InMemoryLockManager) ConfirmSeat(eventID, seatID, holderID string) error {
	mu := m.mutexFor(eventID, seatID)
	mu.Lock()
	defer mu.Unlock()

	seat, err := m.store.GetSeat(eventID, seatID)
	if err != nil {
		return err
	}

	if err := seat.Confirm(holderID); err != nil {
		return err
	}

	return m.store.SaveSeat(seat)
}

// ReleaseSeat implements LockManager.
func (m *InMemoryLockManager) ReleaseSeat(eventID, seatID, holderID string) error {
	mu := m.mutexFor(eventID, seatID)
	mu.Lock()
	defer mu.Unlock()

	seat, err := m.store.GetSeat(eventID, seatID)
	if err != nil {
		return err
	}

	if err := seat.Release(holderID); err != nil {
		return err
	}

	return m.store.SaveSeat(seat)
}

// MarkPaid implements LockManager.
func (m *InMemoryLockManager) MarkPaid(eventID, seatID, holderID string) error {
	mu := m.mutexFor(eventID, seatID)
	mu.Lock()
	defer mu.Unlock()

	seat, err := m.store.GetSeat(eventID, seatID)
	if err != nil {
		return err
	}

	if err := seat.MarkPaid(holderID); err != nil {
		return err
	}

	return m.store.SaveSeat(seat)
}

// ExpireSeat implements LockManager. It is idempotent-safe: if the seat has
// already moved on (a user confirmed or released it between the expiry
// worker's scan and this call acquiring the mutex), it's a no-op rather
// than an error -- the worker's view was simply stale for a moment, which
// is expected under concurrency.
func (m *InMemoryLockManager) ExpireSeat(eventID, seatID string) error {
	mu := m.mutexFor(eventID, seatID)
	mu.Lock()
	defer mu.Unlock()

	seat, err := m.store.GetSeat(eventID, seatID)
	if err != nil {
		return err
	}

	if seat.State != domain.SeatLocked {
		return nil
	}

	if err := seat.Expire(); err != nil {
		return err
	}
	if err := seat.ReleaseFromExpired(); err != nil {
		return err
	}
	return m.store.SaveSeat(seat)
}

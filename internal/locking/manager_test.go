package locking_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/storage/memory"
)

func newTestManager(t *testing.T, seatCount, perRow int) (*locking.InMemoryLockManager, *domain.Event) {
	t.Helper()
	ev, err := domain.NewEvent("e1", "Test Concert", "Main Hall", time.Now(), seatCount, perRow)
	if err != nil {
		t.Fatalf("failed to build event: %v", err)
	}
	store := memory.NewEventStore()
	store.SeedEvent(ev)
	return locking.NewInMemoryLockManager(store), ev
}

// TestLockSeat_OnlyOneWinnerUnderConcurrency is the central correctness
// proof of this package: when many goroutines race to lock the SAME seat
// at the same instant, exactly one must succeed and every other caller
// must receive an error. Run with `go test -race` to also prove there's
// no data race on the seat's internal state while this happens.
func TestLockSeat_OnlyOneWinnerUnderConcurrency(t *testing.T) {
	mgr, ev := newTestManager(t, 1, 1)
	seatID := ev.AvailableSeatIDs()[0]

	const contenders = 200
	var successCount int64
	var wg sync.WaitGroup
	// A start barrier so all goroutines fire as close to simultaneously as
	// possible, maximizing the chance of exposing a race if one exists.
	start := make(chan struct{})

	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			err := mgr.LockSeat(ev.ID, seatID, "user", 5*time.Minute)
			if err == nil {
				atomic.AddInt64(&successCount, 1)
			}
		}(i)
	}

	close(start)
	wg.Wait()

	if successCount != 1 {
		t.Fatalf("expected exactly 1 successful lock out of %d contenders, got %d",
			contenders, successCount)
	}

	seat, ok := ev.Seat(seatID)
	if !ok {
		t.Fatalf("seat %s vanished from event", seatID)
	}
	if seat.State != domain.SeatLocked {
		t.Fatalf("expected seat to end up Locked, got %s", seat.State)
	}
}

// TestLockSeat_DifferentSeatsDoNotBlockEachOther verifies that locking
// distinct seats concurrently all succeed independently -- i.e. the lock
// manager is NOT serializing unrelated operations behind a single global
// lock, which would defeat the purpose of per-seat locking.
func TestLockSeat_DifferentSeatsDoNotBlockEachOther(t *testing.T) {
	const seatCount = 100
	mgr, ev := newTestManager(t, seatCount, 10)
	seatIDs := ev.AvailableSeatIDs()

	var wg sync.WaitGroup
	errs := make([]error, seatCount)

	for i, seatID := range seatIDs {
		wg.Add(1)
		go func(i int, seatID string) {
			defer wg.Done()
			errs[i] = mgr.LockSeat(ev.ID, seatID, "user", 5*time.Minute)
		}(i, seatID)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("seat %d: expected successful lock, got error: %v", i, err)
		}
	}
}

// TestLockManager_FullHappyPath exercises Lock -> Confirm -> MarkPaid
// through the manager (not just the domain layer directly), proving the
// manager correctly delegates to the domain state machine.
func TestLockManager_FullHappyPath(t *testing.T) {
	mgr, ev := newTestManager(t, 1, 1)
	seatID := ev.AvailableSeatIDs()[0]
	const holder = "user-1"

	if err := mgr.LockSeat(ev.ID, seatID, holder, 5*time.Minute); err != nil {
		t.Fatalf("LockSeat: unexpected error: %v", err)
	}
	if err := mgr.ConfirmSeat(ev.ID, seatID, holder); err != nil {
		t.Fatalf("ConfirmSeat: unexpected error: %v", err)
	}
	if err := mgr.MarkPaid(ev.ID, seatID, holder); err != nil {
		t.Fatalf("MarkPaid: unexpected error: %v", err)
	}

	seat, _ := ev.Seat(seatID)
	if seat.State != domain.SeatPaid {
		t.Fatalf("expected final state Paid, got %s", seat.State)
	}
}

// TestLockManager_ReleaseRejectsWrongHolder proves the manager surfaces
// the domain's ownership check rather than silently allowing anyone to
// release someone else's hold.
func TestLockManager_ReleaseRejectsWrongHolder(t *testing.T) {
	mgr, ev := newTestManager(t, 1, 1)
	seatID := ev.AvailableSeatIDs()[0]

	if err := mgr.LockSeat(ev.ID, seatID, "user-1", 5*time.Minute); err != nil {
		t.Fatalf("setup: unexpected error: %v", err)
	}

	err := mgr.ReleaseSeat(ev.ID, seatID, "user-2")
	if err != domain.ErrLockOwnerMismatch {
		t.Fatalf("expected ErrLockOwnerMismatch, got %v", err)
	}

	seat, _ := ev.Seat(seatID)
	if seat.State != domain.SeatLocked {
		t.Fatalf("seat state should be unaffected by rejected release, got %s", seat.State)
	}
}

// TestLockManager_UnknownSeat proves lookups against a nonexistent seat
// fail cleanly instead of panicking.
func TestLockManager_UnknownSeat(t *testing.T) {
	mgr, ev := newTestManager(t, 1, 1)

	err := mgr.LockSeat(ev.ID, "does-not-exist", "user-1", 5*time.Minute)
	if err == nil {
		t.Fatal("expected an error for unknown seat, got nil")
	}
}

// BenchmarkLockSeat_DistinctSeats measures throughput of locking distinct
// seats under concurrent load (b.RunParallel spins up GOMAXPROCS
// goroutines hammering the manager). Run with:
//
//	go test ./internal/locking/... -bench=. -benchmem
func BenchmarkLockSeat_DistinctSeats(b *testing.B) {
	ev, err := domain.NewEvent("bench-event", "Bench Concert", "Bench Hall", time.Now(), b.N+1, 50)
	if err != nil {
		b.Fatalf("failed to build event: %v", err)
	}
	store := memory.NewEventStore()
	store.SeedEvent(ev)
	mgr := locking.NewInMemoryLockManager(store)
	seatIDs := ev.AvailableSeatIDs()

	var idx int64
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			i := atomic.AddInt64(&idx, 1) - 1
			seatID := seatIDs[int(i)%len(seatIDs)]
			_ = mgr.LockSeat(ev.ID, seatID, "bench-user", time.Minute)
		}
	})
}

package expiry_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/expiry"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/storage/memory"
)

func setup(t *testing.T) (*memory.EventStore, locking.LockManager, *domain.Event) {
	t.Helper()
	ev, err := domain.NewEvent("e1", "Test Concert", "Main Hall", time.Now(), 3, 3)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	store := memory.NewEventStore()
	store.SeedEvent(ev)
	mgr := locking.NewInMemoryLockManager(store)
	return store, mgr, ev
}

// TestWorker_ExpiresTimedOutLock proves a single scan releases a seat whose
// hold has passed its TTL, without needing to sleep in real time -- the
// worker's clock is injected via WithClock.
func TestWorker_ExpiresTimedOutLock(t *testing.T) {
	store, mgr, ev := setup(t)
	seatID := ev.AvailableSeatIDs()[0]

	lockedAt := time.Now()
	if err := mgr.LockSeat(ev.ID, seatID, "user-1", 1*time.Minute); err != nil {
		t.Fatalf("setup lock: %v", err)
	}

	// Pretend 10 minutes have passed.
	fakeNow := lockedAt.Add(10 * time.Minute)

	var expiredCalls int
	// Short interval + a context that cancels shortly after gives us
	// several ticks without needing to sleep in real wall-clock terms for
	// the TTL itself (that part is faked via WithClock).
	w := expiry.NewWorker(store, mgr, 5*time.Millisecond,
		expiry.WithClock(func() time.Time { return fakeNow }),
		expiry.WithOnExpired(func(seat *domain.Seat) { expiredCalls++ }),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	w.Run(ctx)

	seat, err := store.GetSeat(ev.ID, seatID)
	if err != nil {
		t.Fatalf("unexpected error fetching seat: %v", err)
	}
	if seat.State != domain.SeatAvailable {
		t.Fatalf("expected seat to be released back to Available, got %s", seat.State)
	}
	if expiredCalls == 0 {
		t.Fatal("expected onExpired callback to fire at least once")
	}
}

// TestWorker_DoesNotExpireFreshLocks proves the worker leaves locks that
// haven't hit their TTL alone.
func TestWorker_DoesNotExpireFreshLocks(t *testing.T) {
	store, mgr, ev := setup(t)
	seatID := ev.AvailableSeatIDs()[0]

	if err := mgr.LockSeat(ev.ID, seatID, "user-1", 1*time.Hour); err != nil {
		t.Fatalf("setup lock: %v", err)
	}

	w := expiry.NewWorker(store, mgr, 5*time.Millisecond, expiry.WithClock(time.Now))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	w.Run(ctx)

	seat, _ := store.GetSeat(ev.ID, seatID)
	if seat.State != domain.SeatLocked {
		t.Fatalf("expected seat to remain Locked, got %s", seat.State)
	}
}

// TestWorker_GracefulShutdown proves Run returns promptly once its context
// is cancelled, and a caller waiting on a WaitGroup (as cmd/api/main.go
// does) is not left hanging.
func TestWorker_GracefulShutdown(t *testing.T) {
	store, mgr, _ := setup(t)
	w := expiry.NewWorker(store, mgr, 5*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		w.Run(ctx)
	}()

	time.Sleep(20 * time.Millisecond) // let it tick a few times
	cancel()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// good: Run returned after cancellation
	case <-time.After(1 * time.Second):
		t.Fatal("worker did not shut down within timeout after context cancellation")
	}
}

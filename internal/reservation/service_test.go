package reservation_test

import (
	"context"
	"testing"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/payment"
	"github.com/yourusername/seatlock/internal/reservation"
	"github.com/yourusername/seatlock/internal/storage/memory"
)

func newTestService(t *testing.T) (*reservation.Service, *domain.Event, *payment.MockProcessor, locking.LockManager) {
	t.Helper()
	ev, err := domain.NewEvent("e1", "Test Concert", "Main Hall", time.Now(), 5, 5)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	store := memory.NewEventStore()
	store.SeedEvent(ev)
	mgr := locking.NewInMemoryLockManager(store)
	orders := memory.NewOrderStore()
	payments := payment.NewMockProcessor()
	svc := reservation.NewService(mgr, store, orders, payments, 5*time.Minute)
	return svc, ev, payments, mgr
}

func TestService_FullHappyPath(t *testing.T) {
	svc, ev, _, _ := newTestService(t)
	seatIDs := ev.AvailableSeatIDs()[:2]

	order, err := svc.CreateOrder(ev.ID, "user-1", seatIDs, "idem-1")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	if order.State != domain.OrderPending {
		t.Fatalf("expected Pending, got %s", order.State)
	}

	order, err = svc.ConfirmOrder(order.ID)
	if err != nil {
		t.Fatalf("ConfirmOrder: %v", err)
	}
	if order.State != domain.OrderConfirmed {
		t.Fatalf("expected Confirmed, got %s", order.State)
	}

	order, charge, err := svc.PayOrder(context.Background(), order.ID)
	if err != nil {
		t.Fatalf("PayOrder: %v", err)
	}
	if order.State != domain.OrderPaid {
		t.Fatalf("expected Paid, got %s", order.State)
	}
	if charge == nil || charge.AmountCents != 10000 {
		t.Fatalf("expected a $100.00 charge for 2 seats, got %+v", charge)
	}
}

func TestService_CreateOrder_IsIdempotent(t *testing.T) {
	svc, ev, _, _ := newTestService(t)
	seatIDs := ev.AvailableSeatIDs()[:1]

	first, err := svc.CreateOrder(ev.ID, "user-1", seatIDs, "idem-1")
	if err != nil {
		t.Fatalf("first CreateOrder: %v", err)
	}

	second, err := svc.CreateOrder(ev.ID, "user-1", seatIDs, "idem-1")
	if err != nil {
		t.Fatalf("second CreateOrder (retry): %v", err)
	}

	if first.ID != second.ID {
		t.Fatalf("expected retry with same idempotency key to return the same order, got %s and %s", first.ID, second.ID)
	}
}

// TestService_CreateOrder_RollsBackOnPartialFailure proves that if seat 2
// of 3 is already taken, seat 1 (locked earlier in the same call) is
// released rather than left orphaned.
func TestService_CreateOrder_RollsBackOnPartialFailure(t *testing.T) {
	svc, ev, _, mgr := newTestService(t)
	seatIDs := ev.AvailableSeatIDs()[:3]

	// Steal the second seat out from under the upcoming CreateOrder call.
	stolen := seatIDs[1]
	if err := mgr.LockSeat(ev.ID, stolen, "thief", 5*time.Minute); err != nil {
		t.Fatalf("setup: failed to pre-lock seat: %v", err)
	}

	_, err := svc.CreateOrder(ev.ID, "user-2", seatIDs, "idem-2")
	if err == nil {
		t.Fatal("expected CreateOrder to fail when a seat is unavailable")
	}

	seat, ok := ev.Seat(seatIDs[0])
	if !ok {
		t.Fatalf("seat %s missing", seatIDs[0])
	}
	if seat.State != domain.SeatAvailable {
		t.Fatalf("expected first seat to be rolled back to Available, got %s", seat.State)
	}
}

func TestService_PayOrder_DeclinedLeavesOrderConfirmed(t *testing.T) {
	svc, ev, payments, _ := newTestService(t)
	seatIDs := ev.AvailableSeatIDs()[:1]

	order, err := svc.CreateOrder(ev.ID, "user-1", seatIDs, "idem-3")
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	order, err = svc.ConfirmOrder(order.ID)
	if err != nil {
		t.Fatalf("ConfirmOrder: %v", err)
	}

	payments.FailFor[order.ID] = true

	_, _, err = svc.PayOrder(context.Background(), order.ID)
	if err == nil {
		t.Fatal("expected payment to be declined")
	}

	got, err := svc.GetOrder(order.ID)
	if err != nil {
		t.Fatalf("GetOrder: %v", err)
	}
	if got.State != domain.OrderConfirmed {
		t.Fatalf("expected order to remain Confirmed after declined payment, got %s", got.State)
	}
}

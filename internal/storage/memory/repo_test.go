package memory_test

import (
	"errors"
	"testing"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/storage/memory"
)

func TestEventStore_GetSeat_NotFound(t *testing.T) {
	store := memory.NewEventStore()

	_, err := store.GetSeat("e1", "does-not-exist")
	if !errors.Is(err, locking.ErrSeatNotFound) {
		t.Fatalf("expected ErrSeatNotFound, got %v", err)
	}
}

func TestEventStore_SeedAndGet(t *testing.T) {
	ev, err := domain.NewEvent("e1", "Test Concert", "Main Hall", time.Now(), 5, 5)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	store := memory.NewEventStore()
	store.SeedEvent(ev)

	seatID := ev.AvailableSeatIDs()[0]
	seat, err := store.GetSeat("e1", seatID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if seat.ID != seatID {
		t.Fatalf("expected seat %s, got %s", seatID, seat.ID)
	}
}

func TestEventStore_SaveSeat_RoundTrips(t *testing.T) {
	store := memory.NewEventStore()
	seat := domain.NewSeat("s1", "e1", "A1")

	if err := store.SaveSeat(seat); err != nil {
		t.Fatalf("unexpected error saving seat: %v", err)
	}

	got, err := store.GetSeat("e1", "s1")
	if err != nil {
		t.Fatalf("unexpected error fetching seat: %v", err)
	}
	if got.Label != "A1" {
		t.Fatalf("expected label A1, got %s", got.Label)
	}
}

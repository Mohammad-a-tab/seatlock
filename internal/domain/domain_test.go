package domain

import (
	"errors"
	"testing"
	"time"
)

// --- Seat state machine -----------------------------------------------

func TestSeat_Lock(t *testing.T) {
	now := time.Now()

	t.Run("locks an available seat", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		if err := s.Lock("user-1", 5*time.Minute, now); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.State != SeatLocked {
			t.Fatalf("expected state Locked, got %s", s.State)
		}
		if s.HolderID != "user-1" {
			t.Fatalf("expected holder user-1, got %s", s.HolderID)
		}
		if !s.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
			t.Fatalf("expected expiry %v, got %v", now.Add(5*time.Minute), s.ExpiresAt)
		}
	})

	t.Run("cannot lock a seat that is already locked", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		if err := s.Lock("user-1", 5*time.Minute, now); err != nil {
			t.Fatalf("setup: unexpected error: %v", err)
		}

		err := s.Lock("user-2", 5*time.Minute, now)
		var invalidErr *ErrInvalidTransition
		if !errors.As(err, &invalidErr) {
			t.Fatalf("expected ErrInvalidTransition, got %v", err)
		}
		if s.HolderID != "user-1" {
			t.Fatalf("holder should remain user-1 after failed lock attempt, got %s", s.HolderID)
		}
	})
}

func TestSeat_Confirm(t *testing.T) {
	now := time.Now()

	t.Run("confirms a locked seat for its holder", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		_ = s.Lock("user-1", 5*time.Minute, now)

		if err := s.Confirm("user-1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.State != SeatReserved {
			t.Fatalf("expected state Reserved, got %s", s.State)
		}
	})

	t.Run("rejects confirm from a non-holder", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		_ = s.Lock("user-1", 5*time.Minute, now)

		err := s.Confirm("user-2")
		if !errors.Is(err, ErrLockOwnerMismatch) {
			t.Fatalf("expected ErrLockOwnerMismatch, got %v", err)
		}
	})

	t.Run("rejects confirm on an unlocked seat", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		err := s.Confirm("user-1")
		if !errors.Is(err, ErrSeatNotLocked) {
			t.Fatalf("expected ErrSeatNotLocked, got %v", err)
		}
	})
}

func TestSeat_MarkPaid(t *testing.T) {
	now := time.Now()

	t.Run("pays a reserved seat", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		_ = s.Lock("user-1", 5*time.Minute, now)
		_ = s.Confirm("user-1")

		if err := s.MarkPaid("user-1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if s.State != SeatPaid {
			t.Fatalf("expected state Paid, got %s", s.State)
		}
	})

	t.Run("rejects paying a seat that was never reserved", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		err := s.MarkPaid("user-1")
		if !errors.Is(err, ErrSeatNotReserved) {
			t.Fatalf("expected ErrSeatNotReserved, got %v", err)
		}
	})

	t.Run("paid is terminal: cannot lock again", func(t *testing.T) {
		s := NewSeat("s1", "e1", "A1")
		_ = s.Lock("user-1", 5*time.Minute, now)
		_ = s.Confirm("user-1")
		_ = s.MarkPaid("user-1")

		err := s.Lock("user-2", 5*time.Minute, now)
		var invalidErr *ErrInvalidTransition
		if !errors.As(err, &invalidErr) {
			t.Fatalf("expected ErrInvalidTransition, got %v", err)
		}
	})
}

func TestSeat_ExpiryFlow(t *testing.T) {
	now := time.Now()
	s := NewSeat("s1", "e1", "A1")
	_ = s.Lock("user-1", 1*time.Millisecond, now)

	later := now.Add(1 * time.Hour)
	if !s.IsExpired(later) {
		t.Fatalf("expected seat to be expired at %v", later)
	}

	if err := s.Expire(); err != nil {
		t.Fatalf("unexpected error expiring seat: %v", err)
	}
	if s.State != SeatExpired {
		t.Fatalf("expected state Expired, got %s", s.State)
	}

	if err := s.ReleaseFromExpired(); err != nil {
		t.Fatalf("unexpected error releasing expired seat: %v", err)
	}
	if s.State != SeatAvailable {
		t.Fatalf("expected state Available after release, got %s", s.State)
	}
	if s.HolderID != "" {
		t.Fatalf("expected holder to be cleared, got %q", s.HolderID)
	}
}

// TestSeat_AllTransitions exhaustively checks the transition table itself,
// independent of the higher-level methods, so any future change to
// transitionTable is forced to update this test consciously.
func TestSeat_AllTransitions(t *testing.T) {
	allStates := []SeatState{SeatAvailable, SeatLocked, SeatReserved, SeatPaid, SeatExpired}

	wantAllowed := map[SeatState]map[SeatState]bool{
		SeatAvailable: {SeatLocked: true},
		SeatLocked:    {SeatReserved: true, SeatExpired: true, SeatAvailable: true},
		SeatReserved:  {SeatPaid: true, SeatAvailable: true},
		SeatPaid:      {},
		SeatExpired:   {SeatAvailable: true},
	}

	for _, from := range allStates {
		for _, to := range allStates {
			got := CanTransition(from, to)
			want := wantAllowed[from][to]
			if got != want {
				t.Errorf("CanTransition(%s, %s) = %v, want %v", from, to, got, want)
			}
		}
	}
}

// --- Event aggregate ----------------------------------------------------

func TestNewEvent_GeneratesSeats(t *testing.T) {
	ev, err := NewEvent("e1", "Test Concert", "Main Hall", time.Now(), 10, 4)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ev.Capacity() != 10 {
		t.Fatalf("expected capacity 10, got %d", ev.Capacity())
	}
	if len(ev.AvailableSeatIDs()) != 10 {
		t.Fatalf("expected 10 available seats, got %d", len(ev.AvailableSeatIDs()))
	}
}

func TestNewEvent_RejectsInvalidInput(t *testing.T) {
	if _, err := NewEvent("e1", "x", "y", time.Now(), 0, 4); err == nil {
		t.Fatal("expected error for zero seatCount")
	}
	if _, err := NewEvent("e1", "x", "y", time.Now(), 10, 0); err == nil {
		t.Fatal("expected error for zero perRow")
	}
}

func TestEvent_SeatCountByState(t *testing.T) {
	ev, _ := NewEvent("e1", "Test Concert", "Main Hall", time.Now(), 3, 3)
	ids := ev.AvailableSeatIDs()

	s, _ := ev.Seat(ids[0])
	_ = s.Lock("user-1", 5*time.Minute, time.Now())

	counts := ev.SeatCountByState()
	if counts[SeatAvailable] != 2 {
		t.Fatalf("expected 2 available, got %d", counts[SeatAvailable])
	}
	if counts[SeatLocked] != 1 {
		t.Fatalf("expected 1 locked, got %d", counts[SeatLocked])
	}
}

// --- Order lifecycle ------------------------------------------------------

func TestNewOrder_RejectsEmptySeatList(t *testing.T) {
	_, err := NewOrder("o1", "e1", "user-1", nil, "idem-1", 5*time.Minute, time.Now())
	if !errors.Is(err, ErrEmptySeatList) {
		t.Fatalf("expected ErrEmptySeatList, got %v", err)
	}
}

func TestOrder_HappyPath(t *testing.T) {
	now := time.Now()
	o, err := NewOrder("o1", "e1", "user-1", []string{"e1-A1"}, "idem-1", 5*time.Minute, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if err := o.Confirm(); err != nil {
		t.Fatalf("unexpected error confirming: %v", err)
	}
	if err := o.MarkPaid(); err != nil {
		t.Fatalf("unexpected error marking paid: %v", err)
	}
	if o.State != OrderPaid {
		t.Fatalf("expected state Paid, got %s", o.State)
	}
}

func TestOrder_PaidIsTerminal(t *testing.T) {
	now := time.Now()
	o, _ := NewOrder("o1", "e1", "user-1", []string{"e1-A1"}, "idem-1", 5*time.Minute, now)
	_ = o.Confirm()
	_ = o.MarkPaid()

	if err := o.Cancel(); err == nil {
		t.Fatal("expected error cancelling a paid order, got nil")
	}
}

func TestOrder_ExpiresAfterTTL(t *testing.T) {
	now := time.Now()
	o, _ := NewOrder("o1", "e1", "user-1", []string{"e1-A1"}, "idem-1", 1*time.Millisecond, now)

	if !o.IsExpired(now.Add(1 * time.Hour)) {
		t.Fatal("expected order to be expired")
	}

	if err := o.Expire(); err != nil {
		t.Fatalf("unexpected error expiring order: %v", err)
	}
	if o.State != OrderExpired {
		t.Fatalf("expected state Expired, got %s", o.State)
	}
}

// TestOrder_DefensiveCopyOfSeatIDs ensures mutating the slice passed into
// NewOrder doesn't affect the Order's internal state (a common subtle bug
// when a struct stores a caller-provided slice by reference).
func TestOrder_DefensiveCopyOfSeatIDs(t *testing.T) {
	seatIDs := []string{"e1-A1", "e1-A2"}
	o, _ := NewOrder("o1", "e1", "user-1", seatIDs, "idem-1", 5*time.Minute, time.Now())

	seatIDs[0] = "MUTATED"

	if o.SeatIDs[0] != "e1-A1" {
		t.Fatalf("expected order's seat IDs to be unaffected by external mutation, got %v", o.SeatIDs)
	}
}

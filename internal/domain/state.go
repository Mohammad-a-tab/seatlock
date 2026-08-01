package domain

import "fmt"

// SeatState represents the lifecycle of a single seat.
//
// Valid lifecycle:
//
//	Available -> Locked -> Reserved -> Paid
//	Locked -> Expired -> Available
//	Locked -> Available (explicit release, e.g. user cancels)
//	Reserved -> Available (payment failed / cancelled before paid)
type SeatState int

const (
	// SeatAvailable means the seat is free and can be locked by anyone.
	SeatAvailable SeatState = iota
	// SeatLocked means a user is currently holding a temporary hold on the
	// seat while they complete checkout. The hold has a TTL.
	SeatLocked
	// SeatReserved means checkout has been confirmed (order created) but
	// payment has not settled yet.
	SeatReserved
	// SeatPaid is the terminal successful state: the seat is sold.
	SeatPaid
	// SeatExpired is a transient state used by the expiry worker before the
	// seat is returned to Available. Modeled explicitly (rather than jumping
	// straight back to Available) so we have an auditable trail of "this
	// seat's hold timed out" instead of it looking identical to a normal
	// release.
	SeatExpired
)

func (s SeatState) String() string {
	switch s {
	case SeatAvailable:
		return "available"
	case SeatLocked:
		return "locked"
	case SeatReserved:
		return "reserved"
	case SeatPaid:
		return "paid"
	case SeatExpired:
		return "expired"
	default:
		return fmt.Sprintf("unknown(%d)", int(s))
	}
}

// transitionTable encodes every legal state transition. Any transition not
// present here is rejected. Keeping this as an explicit table (rather than
// scattering "if" checks through the code) makes the state machine easy to
// audit and easy to unit test exhaustively.
var transitionTable = map[SeatState]map[SeatState]bool{
	SeatAvailable: {
		SeatLocked: true,
	},
	SeatLocked: {
		SeatReserved: true, // checkout confirmed
		SeatExpired:  true, // TTL elapsed, expiry worker fires
		SeatAvailable: true, // explicit release (user cancels before confirming)
	},
	SeatReserved: {
		SeatPaid:      true, // payment succeeded
		SeatAvailable: true, // payment failed / order cancelled
	},
	SeatPaid: {
		// Terminal state. No transitions out in this domain model.
	},
	SeatExpired: {
		SeatAvailable: true, // expiry worker returns the seat to the pool
	},
}

// ErrInvalidTransition is returned when a transition is not allowed by the
// state machine.
type ErrInvalidTransition struct {
	From SeatState
	To   SeatState
}

func (e *ErrInvalidTransition) Error() string {
	return fmt.Sprintf("invalid seat state transition: %s -> %s", e.From, e.To)
}

// CanTransition reports whether moving from `from` to `to` is legal.
func CanTransition(from, to SeatState) bool {
	allowed, ok := transitionTable[from]
	if !ok {
		return false
	}
	return allowed[to]
}

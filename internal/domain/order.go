package domain

import (
	"errors"
	"time"
)

// OrderState models the lifecycle of an order, which is separate from (but
// driven in lockstep with) the seat state machine. An order can cover
// multiple seats; the order's own state gives us one place to reason about
// "did this checkout attempt succeed" independent of per-seat bookkeeping.
type OrderState int

const (
	OrderPending OrderState = iota
	OrderConfirmed
	OrderPaid
	OrderCancelled
	OrderExpired
)

func (o OrderState) String() string {
	switch o {
	case OrderPending:
		return "pending"
	case OrderConfirmed:
		return "confirmed"
	case OrderPaid:
		return "paid"
	case OrderCancelled:
		return "cancelled"
	case OrderExpired:
		return "expired"
	default:
		return "unknown"
	}
}

var orderTransitionTable = map[OrderState]map[OrderState]bool{
	OrderPending: {
		OrderConfirmed: true,
		OrderCancelled: true,
		OrderExpired:   true,
	},
	OrderConfirmed: {
		OrderPaid:      true,
		OrderCancelled: true,
		OrderExpired:   true,
	},
	OrderPaid:      {}, // terminal
	OrderCancelled: {}, // terminal
	OrderExpired:   {}, // terminal
}

// ErrInvalidOrderTransition mirrors ErrInvalidTransition but for orders,
// kept distinct so callers can type-switch on the right error type.
type ErrInvalidOrderTransition struct {
	From OrderState
	To   OrderState
}

func (e *ErrInvalidOrderTransition) Error() string {
	return "invalid order state transition: " + e.From.String() + " -> " + e.To.String()
}

// ErrEmptySeatList is returned when trying to create an order with no seats.
var ErrEmptySeatList = errors.New("order must contain at least one seat")

// IdempotencyKey is a client-supplied key used to make "create order"
// requests safe to retry. Two requests with the same key must resolve to
// the same Order rather than creating a duplicate.
type IdempotencyKey string

// Order represents a single checkout attempt covering one or more seats.
type Order struct {
	ID             string
	EventID        string
	UserID         string
	SeatIDs        []string
	State          OrderState
	IdempotencyKey IdempotencyKey

	CreatedAt time.Time
	ExpiresAt time.Time
}

// NewOrder creates a new pending order for the given seats. ttl controls how
// long the user has to complete payment before the order (and the
// underlying seat locks) expire.
func NewOrder(id, eventID, userID string, seatIDs []string, key IdempotencyKey, ttl time.Duration, now time.Time) (*Order, error) {
	if len(seatIDs) == 0 {
		return nil, ErrEmptySeatList
	}
	return &Order{
		ID:             id,
		EventID:        eventID,
		UserID:         userID,
		SeatIDs:        append([]string(nil), seatIDs...), // defensive copy
		State:          OrderPending,
		IdempotencyKey: key,
		CreatedAt:      now,
		ExpiresAt:      now.Add(ttl),
	}, nil
}

func (o *Order) canTransition(to OrderState) bool {
	allowed, ok := orderTransitionTable[o.State]
	if !ok {
		return false
	}
	return allowed[to]
}

// Confirm marks the order as confirmed (all seats successfully moved to
// Reserved).
func (o *Order) Confirm() error {
	if !o.canTransition(OrderConfirmed) {
		return &ErrInvalidOrderTransition{From: o.State, To: OrderConfirmed}
	}
	o.State = OrderConfirmed
	return nil
}

// MarkPaid marks the order as fully paid.
func (o *Order) MarkPaid() error {
	if !o.canTransition(OrderPaid) {
		return &ErrInvalidOrderTransition{From: o.State, To: OrderPaid}
	}
	o.State = OrderPaid
	return nil
}

// Cancel marks the order as cancelled by the user.
func (o *Order) Cancel() error {
	if !o.canTransition(OrderCancelled) {
		return &ErrInvalidOrderTransition{From: o.State, To: OrderCancelled}
	}
	o.State = OrderCancelled
	return nil
}

// Expire marks the order as expired (TTL elapsed before payment).
func (o *Order) Expire() error {
	if !o.canTransition(OrderExpired) {
		return &ErrInvalidOrderTransition{From: o.State, To: OrderExpired}
	}
	o.State = OrderExpired
	return nil
}

// IsExpired reports whether the order's TTL has elapsed as of `now`.
func (o *Order) IsExpired(now time.Time) bool {
	return (o.State == OrderPending || o.State == OrderConfirmed) &&
		!o.ExpiresAt.IsZero() && now.After(o.ExpiresAt)
}

// Package payment defines the payment-processing dependency of the
// reservation service. Only a mock implementation is provided here -- a
// real payment provider (Stripe, etc.) would implement the same
// Processor interface, so reservation.Service never needs to change.
package payment

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// ErrDeclined indicates the payment provider declined the charge.
var ErrDeclined = errors.New("payment declined")

// Charge represents a single payment attempt result.
type Charge struct {
	TransactionID string
	OrderID       string
	AmountCents   int64
}

// Processor is the payment dependency of the reservation service.
type Processor interface {
	// Charge attempts to charge amountCents for the given order and
	// idempotency key. Implementations MUST be idempotent on
	// idempotencyKey: calling Charge twice with the same key must not
	// double-charge.
	Charge(ctx context.Context, orderID string, amountCents int64, idempotencyKey string) (*Charge, error)
}

// MockProcessor is an in-memory Processor useful for development, tests,
// and demos. It never talks to a real payment network.
//
// By default it always succeeds. Set FailFor to force specific order IDs
// to be declined, to exercise error-handling paths (e.g. an order stays
// Reserved -- not Paid -- when payment fails, and the seat remains held
// until the order's own TTL expires and the expiry worker releases it).
type MockProcessor struct {
	mu       sync.Mutex
	seen     map[string]*Charge // idempotencyKey -> result, for idempotent replays
	nextID   int
	FailFor  map[string]bool // orderID -> force decline
}

// NewMockProcessor creates a mock payment processor.
func NewMockProcessor() *MockProcessor {
	return &MockProcessor{
		seen:    make(map[string]*Charge),
		FailFor: make(map[string]bool),
	}
}

// Charge implements Processor.
func (p *MockProcessor) Charge(_ context.Context, orderID string, amountCents int64, idempotencyKey string) (*Charge, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, ok := p.seen[idempotencyKey]; ok {
		// Idempotent replay: same key, return the original result rather
		// than charging again.
		return existing, nil
	}

	if p.FailFor[orderID] {
		return nil, fmt.Errorf("%w: order %s", ErrDeclined, orderID)
	}

	p.nextID++
	c := &Charge{
		TransactionID: fmt.Sprintf("txn_%d", p.nextID),
		OrderID:       orderID,
		AmountCents:   amountCents,
	}
	p.seen[idempotencyKey] = c
	return c, nil
}

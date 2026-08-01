// Package reservation orchestrates the full checkout flow: locking seats,
// creating orders, confirming, paying, and cancelling -- coordinating the
// domain state machines (internal/domain) with the concurrency-safe
// locking layer (internal/locking) and payment processing
// (internal/payment). This is the layer the HTTP API (phase 5) calls into;
// it contains no transport-specific code so it could equally be driven by
// gRPC or a CLI.
package reservation

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/payment"
)

// pricePerSeatCents is a placeholder flat price used by the mock payment
// flow. A real system would look this up per event/seat tier.
const pricePerSeatCents = 5000 // $50.00

// Service is the reservation use-case orchestrator.
type Service struct {
	locks      locking.LockManager
	eventStore locking.EventStore
	orders     OrderStore
	payments   payment.Processor
	holdTTL    time.Duration
	logger     *slog.Logger
	now        func() time.Time
}

// Option configures a Service.
type Option func(*Service)

// WithLogger overrides the default logger.
func WithLogger(l *slog.Logger) Option {
	return func(s *Service) { s.logger = l }
}

// WithClock overrides the time source. Intended for tests.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// NewService builds a reservation Service. holdTTL controls how long a
// locked seat (and the order covering it) remains valid before the
// expiry worker reclaims it.
func NewService(locks locking.LockManager, eventStore locking.EventStore, orders OrderStore, payments payment.Processor, holdTTL time.Duration, opts ...Option) *Service {
	s := &Service{
		locks:      locks,
		eventStore: eventStore,
		orders:     orders,
		payments:   payments,
		holdTTL:    holdTTL,
		logger:     slog.Default(),
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ListAvailableSeats returns the IDs of currently-available seats for an
// event, for rendering a seat map.
func (s *Service) ListAvailableSeats(eventID string) ([]string, error) {
	seats, err := s.eventStore.ListSeatsByEvent(eventID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, seat := range seats {
		if seat.State == domain.SeatAvailable {
			ids = append(ids, seat.ID)
		}
	}
	return ids, nil
}

// CreateOrder locks every seat in seatIDs on behalf of userID and creates
// a Pending order covering them.
//
// Idempotency: if idempotencyKey has already been used, the existing
// order is returned as-is rather than attempting to lock seats again --
// this is what makes it safe for a client to retry a "buy these seats"
// request after a timeout without risking a duplicate order.
//
// Partial-failure handling: seats are locked one at a time; if any lock
// fails partway through (e.g. someone else grabbed seat 3 of 4 first),
// every seat successfully locked so far in this call is released before
// returning the error, so a failed CreateOrder never leaves orphaned
// holds behind.
func (s *Service) CreateOrder(eventID, userID string, seatIDs []string, idempotencyKey domain.IdempotencyKey) (*domain.Order, error) {
	if idempotencyKey != "" {
		if existing, err := s.orders.GetOrderByIdempotencyKey(idempotencyKey); err == nil {
			return existing, nil
		}
	}

	locked := make([]string, 0, len(seatIDs))
	for _, seatID := range seatIDs {
		if err := s.locks.LockSeat(eventID, seatID, userID, s.holdTTL); err != nil {
			s.rollbackLocks(eventID, userID, locked)
			return nil, fmt.Errorf("locking seat %s: %w", seatID, err)
		}
		locked = append(locked, seatID)
	}

	order, err := domain.NewOrder(newID("order"), eventID, userID, seatIDs, idempotencyKey, s.holdTTL, s.now())
	if err != nil {
		s.rollbackLocks(eventID, userID, locked)
		return nil, err
	}

	if err := s.orders.SaveOrder(order); err != nil {
		s.rollbackLocks(eventID, userID, locked)
		return nil, fmt.Errorf("saving order: %w", err)
	}

	return order, nil
}

func (s *Service) rollbackLocks(eventID, userID string, seatIDs []string) {
	for _, seatID := range seatIDs {
		if err := s.locks.ReleaseSeat(eventID, seatID, userID); err != nil {
			s.logger.Error("failed to roll back seat lock", "seat_id", seatID, "error", err)
		}
	}
}

// ConfirmOrder moves every seat in the order from Locked to Reserved, and
// the order itself from Pending to Confirmed.
func (s *Service) ConfirmOrder(orderID string) (*domain.Order, error) {
	order, err := s.getLiveOrder(orderID)
	if err != nil {
		return nil, err
	}
	if order.State != domain.OrderPending {
		return nil, fmt.Errorf("order %s is %s, expected pending", orderID, order.State)
	}

	for _, seatID := range order.SeatIDs {
		if err := s.locks.ConfirmSeat(order.EventID, seatID, order.UserID); err != nil {
			return nil, fmt.Errorf("confirming seat %s: %w", seatID, err)
		}
	}

	if err := order.Confirm(); err != nil {
		return nil, err
	}
	if err := s.orders.SaveOrder(order); err != nil {
		return nil, fmt.Errorf("saving order: %w", err)
	}
	return order, nil
}

// PayOrder charges the order's total and, on success, marks every seat
// Paid and the order Paid. On a declined charge, the order and its seats
// are left exactly as they were (still Confirmed/Reserved) so the caller
// can retry payment, or let the hold's TTL lapse and the expiry worker
// reclaim the seats.
func (s *Service) PayOrder(ctx context.Context, orderID string) (*domain.Order, *payment.Charge, error) {
	order, err := s.getLiveOrder(orderID)
	if err != nil {
		return nil, nil, err
	}
	if order.State != domain.OrderConfirmed {
		return nil, nil, fmt.Errorf("order %s is %s, expected confirmed", orderID, order.State)
	}

	amount := int64(len(order.SeatIDs)) * pricePerSeatCents
	charge, err := s.payments.Charge(ctx, order.ID, amount, string(order.IdempotencyKey)+":charge")
	if err != nil {
		return order, nil, fmt.Errorf("payment failed: %w", err)
	}

	for _, seatID := range order.SeatIDs {
		if err := s.locks.MarkPaid(order.EventID, seatID, order.UserID); err != nil {
			// Payment succeeded but a seat couldn't be marked paid -- this
			// indicates a serious inconsistency (e.g. the seat expired in
			// the tiny window between confirm and pay). Surface loudly;
			// a production system would alert here and likely trigger a
			// refund flow, which is out of scope for this project.
			s.logger.Error("payment succeeded but seat could not be marked paid",
				"order_id", order.ID, "seat_id", seatID, "error", err)
			return order, charge, fmt.Errorf("inconsistent state marking seat %s paid: %w", seatID, err)
		}
	}

	if err := order.MarkPaid(); err != nil {
		return order, charge, err
	}
	if err := s.orders.SaveOrder(order); err != nil {
		return order, charge, fmt.Errorf("saving order: %w", err)
	}
	return order, charge, nil
}

// CancelOrder releases every seat held by the order and marks the order
// Cancelled.
func (s *Service) CancelOrder(orderID string) (*domain.Order, error) {
	order, err := s.getLiveOrder(orderID)
	if err != nil {
		return nil, err
	}

	for _, seatID := range order.SeatIDs {
		if err := s.locks.ReleaseSeat(order.EventID, seatID, order.UserID); err != nil {
			s.logger.Warn("failed to release seat during cancel",
				"order_id", order.ID, "seat_id", seatID, "error", err)
		}
	}

	if err := order.Cancel(); err != nil {
		return nil, err
	}
	if err := s.orders.SaveOrder(order); err != nil {
		return nil, fmt.Errorf("saving order: %w", err)
	}
	return order, nil
}

// GetOrder fetches an order, lazily transitioning it to Expired if its TTL
// has elapsed. This substitutes for a dedicated order-expiry worker: seat
// expiry is handled proactively by internal/expiry, and since an order is
// meaningless once its seats are gone, resolving the order's own state on
// read is sufficient and keeps the system simpler.
func (s *Service) GetOrder(orderID string) (*domain.Order, error) {
	return s.getLiveOrder(orderID)
}

func (s *Service) getLiveOrder(orderID string) (*domain.Order, error) {
	order, err := s.orders.GetOrder(orderID)
	if err != nil {
		return nil, err
	}
	if order.IsExpired(s.now()) {
		if err := order.Expire(); err == nil {
			_ = s.orders.SaveOrder(order)
		}
	}
	return order, nil
}

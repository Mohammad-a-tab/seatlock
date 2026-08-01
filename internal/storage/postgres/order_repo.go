package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/reservation"
)

// OrderStore implements reservation.OrderStore against a Postgres `orders`
// table (see deploy/migrations/0001_init.sql). Idempotency is enforced
// both here (lookup by key) and at the database level (UNIQUE constraint
// on idempotency_key), so even two concurrent requests racing to create
// an order with the same key can't both succeed at the DB layer.
type OrderStore struct {
	db *sql.DB
}

// NewOrderStore builds an OrderStore.
func NewOrderStore(db *sql.DB) *OrderStore {
	return &OrderStore{db: db}
}

// SaveOrder implements reservation.OrderStore.
func (s *OrderStore) SaveOrder(order *domain.Order) error {
	seatIDsJSON, err := marshalSeatIDs(order.SeatIDs)
	if err != nil {
		return fmt.Errorf("marshaling seat IDs for order %s: %w", order.ID, err)
	}

	var idempotencyKey any
	if order.IdempotencyKey != "" {
		idempotencyKey = string(order.IdempotencyKey)
	}

	_, err = s.db.ExecContext(context.Background(), `
		INSERT INTO orders (id, event_id, user_id, seat_ids, state, idempotency_key, created_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET
			state = EXCLUDED.state,
			seat_ids = EXCLUDED.seat_ids,
			expires_at = EXCLUDED.expires_at`,
		order.ID, order.EventID, order.UserID, seatIDsJSON, order.State.String(),
		idempotencyKey, order.CreatedAt, order.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("saving order %s: %w", order.ID, err)
	}
	return nil
}

// GetOrder implements reservation.OrderStore.
func (s *OrderStore) GetOrder(orderID string) (*domain.Order, error) {
	row := s.db.QueryRowContext(context.Background(), `
		SELECT id, event_id, user_id, seat_ids, state, idempotency_key, created_at, expires_at
		FROM orders WHERE id = $1`, orderID)
	return scanOrder(row)
}

// GetOrderByIdempotencyKey implements reservation.OrderStore.
func (s *OrderStore) GetOrderByIdempotencyKey(key domain.IdempotencyKey) (*domain.Order, error) {
	row := s.db.QueryRowContext(context.Background(), `
		SELECT id, event_id, user_id, seat_ids, state, idempotency_key, created_at, expires_at
		FROM orders WHERE idempotency_key = $1`, string(key))
	return scanOrder(row)
}

var _ reservation.OrderStore = (*OrderStore)(nil) // compile-time interface check

func scanOrder(row rowScanner) (*domain.Order, error) {
	var (
		o           domain.Order
		seatIDsJSON []byte
		state       string
		idemKey     sql.NullString
	)
	if err := row.Scan(&o.ID, &o.EventID, &o.UserID, &seatIDsJSON, &state, &idemKey, &o.CreatedAt, &o.ExpiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, reservation.ErrOrderNotFound
		}
		return nil, err
	}

	seatIDs, err := unmarshalSeatIDs(seatIDsJSON)
	if err != nil {
		return nil, fmt.Errorf("unmarshaling seat IDs for order %s: %w", o.ID, err)
	}
	o.SeatIDs = seatIDs
	o.State = stringToOrderState(state)
	if idemKey.Valid {
		o.IdempotencyKey = domain.IdempotencyKey(idemKey.String)
	}
	return &o, nil
}

func stringToOrderState(s string) domain.OrderState {
	switch s {
	case "pending":
		return domain.OrderPending
	case "confirmed":
		return domain.OrderConfirmed
	case "paid":
		return domain.OrderPaid
	case "cancelled":
		return domain.OrderCancelled
	case "expired":
		return domain.OrderExpired
	default:
		return domain.OrderPending
	}
}

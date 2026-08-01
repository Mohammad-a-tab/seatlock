package reservation

import (
	"errors"

	"github.com/yourusername/seatlock/internal/domain"
)

// ErrOrderNotFound is returned when an order lookup fails.
var ErrOrderNotFound = errors.New("order not found")

// OrderStore is the persistence dependency of the reservation service for
// orders. Like locking.EventStore, this is an interface specifically so
// the in-memory implementation used through phase 5 can be swapped for a
// Postgres-backed one in phase 6 without touching Service.
type OrderStore interface {
	SaveOrder(order *domain.Order) error
	GetOrder(orderID string) (*domain.Order, error)

	// GetOrderByIdempotencyKey supports idempotent order creation: if a
	// client retries a "create order" request with the same key (e.g.
	// after a network timeout where they're not sure if the first attempt
	// landed), we return the existing order instead of creating a
	// duplicate. Returns ErrOrderNotFound if no order has that key yet.
	GetOrderByIdempotencyKey(key domain.IdempotencyKey) (*domain.Order, error)
}

package memory

import (
	"sync"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/reservation"
)

// OrderStore is a concurrency-safe, in-memory implementation of
// reservation.OrderStore. As with EventStore, this is a real
// implementation of a real interface used deliberately for phases 2-5;
// internal/storage/postgres provides the phase-6 replacement.
type OrderStore struct {
	mu             sync.RWMutex
	orders         map[string]*domain.Order               // orderID -> order
	byIdempotency  map[domain.IdempotencyKey]string        // idempotency key -> orderID
}

// NewOrderStore creates an empty order store.
func NewOrderStore() *OrderStore {
	return &OrderStore{
		orders:        make(map[string]*domain.Order),
		byIdempotency: make(map[domain.IdempotencyKey]string),
	}
}

// SaveOrder implements reservation.OrderStore.
func (s *OrderStore) SaveOrder(order *domain.Order) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.orders[order.ID] = order
	if order.IdempotencyKey != "" {
		s.byIdempotency[order.IdempotencyKey] = order.ID
	}
	return nil
}

// GetOrder implements reservation.OrderStore.
func (s *OrderStore) GetOrder(orderID string) (*domain.Order, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	o, ok := s.orders[orderID]
	if !ok {
		return nil, reservation.ErrOrderNotFound
	}
	return o, nil
}

// GetOrderByIdempotencyKey implements reservation.OrderStore.
func (s *OrderStore) GetOrderByIdempotencyKey(key domain.IdempotencyKey) (*domain.Order, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	orderID, ok := s.byIdempotency[key]
	if !ok {
		return nil, reservation.ErrOrderNotFound
	}
	return s.orders[orderID], nil
}

var _ reservation.OrderStore = (*OrderStore)(nil) // compile-time interface check

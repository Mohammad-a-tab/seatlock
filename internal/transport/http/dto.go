package http

import (
	"time"

	"github.com/yourusername/seatlock/internal/domain"
)

type errorResponse struct {
	Error string `json:"error"`
}

type availableSeatsResponse struct {
	EventID string   `json:"event_id"`
	SeatIDs []string `json:"available_seat_ids"`
}

type createOrderRequest struct {
	UserID  string   `json:"user_id"`
	SeatIDs []string `json:"seat_ids"`
}

type payResponse struct {
	Order         orderResponse `json:"order"`
	TransactionID string        `json:"transaction_id"`
	AmountCents   int64         `json:"amount_cents"`
}

type orderResponse struct {
	ID        string    `json:"id"`
	EventID   string    `json:"event_id"`
	UserID    string    `json:"user_id"`
	SeatIDs   []string  `json:"seat_ids"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func toOrderResponse(o *domain.Order) orderResponse {
	return orderResponse{
		ID:        o.ID,
		EventID:   o.EventID,
		UserID:    o.UserID,
		SeatIDs:   o.SeatIDs,
		State:     o.State.String(),
		CreatedAt: o.CreatedAt,
		ExpiresAt: o.ExpiresAt,
	}
}

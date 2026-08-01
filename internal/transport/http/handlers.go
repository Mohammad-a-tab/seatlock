package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/payment"
	"github.com/yourusername/seatlock/internal/reservation"
)

// Handlers holds the dependencies HTTP handlers need. It has no knowledge
// of routing (see routes.go) or persistence internals -- everything goes
// through reservation.Service.
type Handlers struct {
	svc    *reservation.Service
	logger *slog.Logger
}

// NewHandlers builds a Handlers.
func NewHandlers(svc *reservation.Service, logger *slog.Logger) *Handlers {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handlers{svc: svc, logger: logger}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("failed to encode JSON response", "error", err)
	}
}

// statusFor maps domain/locking/payment errors to HTTP status codes. This
// keeps handlers free of long if/else error-type chains and gives us one
// place to keep the mapping correct as new error types are introduced.
func statusFor(err error) int {
	switch {
	case errors.Is(err, reservation.ErrOrderNotFound), errors.Is(err, locking.ErrSeatNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrLockOwnerMismatch),
		errors.Is(err, domain.ErrSeatNotLocked),
		errors.Is(err, domain.ErrSeatNotReserved),
		errors.Is(err, domain.ErrEmptySeatList):
		return http.StatusConflict
	case errors.Is(err, payment.ErrDeclined):
		return http.StatusPaymentRequired
	default:
		var invalidTransition *domain.ErrInvalidTransition
		if errors.As(err, &invalidTransition) {
			return http.StatusConflict
		}
		return http.StatusInternalServerError
	}
}

func writeError(w http.ResponseWriter, err error) {
	writeJSON(w, statusFor(err), errorResponse{Error: err.Error()})
}

// GetAvailableSeats handles GET /events/{eventID}/seats
func (h *Handlers) GetAvailableSeats(w http.ResponseWriter, r *http.Request) {
	eventID := r.PathValue("eventID")

	seatIDs, err := h.svc.ListAvailableSeats(eventID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, availableSeatsResponse{EventID: eventID, SeatIDs: seatIDs})
}

// CreateOrder handles POST /events/{eventID}/orders
//
// Idempotency: clients should send an "Idempotency-Key" header. Retrying
// the same request (e.g. after a client-side timeout) with the same key
// returns the original order instead of creating a duplicate / attempting
// to lock already-held seats again.
func (h *Handlers) CreateOrder(w http.ResponseWriter, r *http.Request) {
	eventID := r.PathValue("eventID")

	var req createOrderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body: " + err.Error()})
		return
	}
	if req.UserID == "" || len(req.SeatIDs) == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "user_id and seat_ids are required"})
		return
	}

	idempotencyKey := domain.IdempotencyKey(r.Header.Get("Idempotency-Key"))

	order, err := h.svc.CreateOrder(eventID, req.UserID, req.SeatIDs, idempotencyKey)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toOrderResponse(order))
}

// GetOrder handles GET /orders/{orderID}
func (h *Handlers) GetOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("orderID")

	order, err := h.svc.GetOrder(orderID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrderResponse(order))
}

// ConfirmOrder handles POST /orders/{orderID}/confirm
func (h *Handlers) ConfirmOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("orderID")

	order, err := h.svc.ConfirmOrder(orderID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrderResponse(order))
}

// PayOrder handles POST /orders/{orderID}/pay
func (h *Handlers) PayOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("orderID")

	order, charge, err := h.svc.PayOrder(r.Context(), orderID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payResponse{
		Order:         toOrderResponse(order),
		TransactionID: charge.TransactionID,
		AmountCents:   charge.AmountCents,
	})
}

// CancelOrder handles POST /orders/{orderID}/cancel
func (h *Handlers) CancelOrder(w http.ResponseWriter, r *http.Request) {
	orderID := r.PathValue("orderID")

	order, err := h.svc.CancelOrder(orderID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toOrderResponse(order))
}

// Healthz handles GET /healthz
func (h *Handlers) Healthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

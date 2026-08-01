package http

import (
	"log/slog"
	"net/http"

	"github.com/yourusername/seatlock/internal/queue"
)

// NewRouter builds the full HTTP handler for the service: route table plus
// the standard middleware chain (logging outermost, then panic recovery,
// then rate limiting; the waiting room is applied only to the
// reservation-critical write endpoints, not health checks).
//
// Uses the standard library's http.ServeMux (Go 1.22+), which supports
// method-specific patterns and {wildcard} path parameters natively -- no
// third-party router dependency needed.
func NewRouter(h *Handlers, limiter *queue.PerKeyLimiter, room *queue.WaitingRoom, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", h.Healthz)
	mux.HandleFunc("GET /events/{eventID}/seats", h.GetAvailableSeats)
	mux.HandleFunc("GET /orders/{orderID}", h.GetOrder)

	// Reservation-critical write paths go through the waiting room so a
	// burst at on-sale time queues briefly instead of overwhelming the
	// service.
	criticalWrite := func(handler http.HandlerFunc) http.Handler {
		return Chain(handler, WaitingRoomMiddleware(room))
	}
	mux.Handle("POST /events/{eventID}/orders", criticalWrite(h.CreateOrder))
	mux.Handle("POST /orders/{orderID}/confirm", criticalWrite(h.ConfirmOrder))
	mux.Handle("POST /orders/{orderID}/pay", criticalWrite(h.PayOrder))
	mux.Handle("POST /orders/{orderID}/cancel", criticalWrite(h.CancelOrder))

	return Chain(mux,
		LoggingMiddleware(logger),
		RecoveryMiddleware(logger),
		RateLimitMiddleware(limiter),
	)
}

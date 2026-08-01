package http

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/yourusername/seatlock/internal/queue"
)

// Middleware wraps an http.Handler with additional behavior.
type Middleware func(http.Handler) http.Handler

// Chain applies middlewares in the order given, so Chain(h, A, B, C) runs
// as A(B(C(h))) -- i.e. A is outermost and runs first.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// statusRecorder captures the status code written by downstream handlers
// so logging middleware can report it (http.ResponseWriter doesn't
// expose what was written).
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// LoggingMiddleware logs one structured line per request: method, path,
// status, and latency.
func LoggingMiddleware(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		})
	}
}

// RecoveryMiddleware converts a panic in any downstream handler into a 500
// response instead of crashing the whole server, and logs the panic value
// for debugging.
func RecoveryMiddleware(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("panic recovered", "panic", rec, "path", r.URL.Path)
					writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal server error"})
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// RateLimitMiddleware rejects requests over the configured per-client-IP
// rate with 429 Too Many Requests. Uses RemoteAddr as the key; behind a
// real load balancer you'd key off a trusted X-Forwarded-For value
// instead.
func RateLimitMiddleware(limiter *queue.PerKeyLimiter) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.RemoteAddr
			if !limiter.Allow(key) {
				writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: "rate limit exceeded, please slow down"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// WaitingRoomMiddleware admits at most the waiting room's capacity worth
// of requests into the reservation-critical endpoints at once, blocking
// (up to the request's own context deadline) rather than rejecting
// outright -- appropriate for the brief burst right when an event goes on
// sale, as opposed to sustained overload (which RateLimitMiddleware
// guards against per-client).
func WaitingRoomMiddleware(room *queue.WaitingRoom) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ticket, err := room.Enter(r.Context())
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "server is busy, please retry shortly"})
				return
			}
			defer ticket.Leave()

			next.ServeHTTP(w, r)
		})
	}
}

// Package expiry implements the background worker responsible for
// releasing seat holds whose TTL has elapsed, so a user who locks a seat
// and abandons checkout doesn't keep it unavailable forever.
package expiry

import (
	"context"
	"log/slog"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
)

// Worker periodically scans for Locked seats past their TTL and expires
// them via the LockManager.
type Worker struct {
	store    locking.EventStore
	manager  locking.LockManager
	interval time.Duration
	logger   *slog.Logger

	// now is overridable in tests so we don't need real sleeps to prove
	// expiry logic works.
	now func() time.Time

	// onExpired, if set, is called after a seat is successfully expired.
	// Hook point for metrics/notifications in later phases.
	onExpired func(seat *domain.Seat)
}

// Option configures a Worker.
type Option func(*Worker)

// WithLogger overrides the default logger.
func WithLogger(l *slog.Logger) Option {
	return func(w *Worker) { w.logger = l }
}

// WithClock overrides the time source. Intended for tests.
func WithClock(now func() time.Time) Option {
	return func(w *Worker) { w.now = now }
}

// WithOnExpired registers a callback invoked after each successful expiry.
func WithOnExpired(fn func(seat *domain.Seat)) Option {
	return func(w *Worker) { w.onExpired = fn }
}

// NewWorker builds an expiry worker that scans every `interval`.
func NewWorker(store locking.EventStore, manager locking.LockManager, interval time.Duration, opts ...Option) *Worker {
	w := &Worker{
		store:    store,
		manager:  manager,
		interval: interval,
		logger:   slog.Default(),
		now:      time.Now,
	}
	for _, opt := range opts {
		opt(w)
	}
	return w
}

// Run blocks, scanning on every tick, until ctx is cancelled. It's meant to
// be launched in its own goroutine by the caller (see cmd/api/main.go),
// which owns the ctx and can cancel it as part of a graceful shutdown
// sequence (see the package doc comment on graceful shutdown below).
//
// Graceful shutdown: Run does not swallow ctx cancellation mid-tick -- once
// select observes ctx.Done(), it returns immediately rather than starting
// a new scan. The caller should wait on a sync.WaitGroup (or similar) for
// Run to return before considering shutdown complete, guaranteeing no
// expiry tick is left half-applied.
func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	w.logger.Info("expiry worker started", "interval", w.interval)

	for {
		select {
		case <-ctx.Done():
			w.logger.Info("expiry worker stopping")
			return
		case <-ticker.C:
			w.tick(ctx)
		}
	}
}

// tick performs a single scan-and-expire pass.
func (w *Worker) tick(ctx context.Context) {
	locked, err := w.store.ListLockedSeats()
	if err != nil {
		w.logger.Error("failed to list locked seats", "error", err)
		return
	}

	now := w.now()
	for _, seat := range locked {
		select {
		case <-ctx.Done():
			// Shutdown requested mid-scan: stop processing further seats
			// rather than racing the shutdown sequence.
			return
		default:
		}

		if !seat.IsExpired(now) {
			continue
		}

		if err := w.manager.ExpireSeat(seat.EventID, seat.ID); err != nil {
			w.logger.Error("failed to expire seat",
				"event_id", seat.EventID, "seat_id", seat.ID, "error", err)
			continue
		}

		w.logger.Info("seat expired", "event_id", seat.EventID, "seat_id", seat.ID)
		if w.onExpired != nil {
			w.onExpired(seat)
		}
	}
}

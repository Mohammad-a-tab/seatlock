// Command api runs the SeatLock HTTP service: seat locking, the expiry
// worker, and the REST API, wired together with either in-memory or
// Postgres-backed storage depending on whether DATABASE_URL is set.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/expiry"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/payment"
	"github.com/yourusername/seatlock/internal/platform/config"
	applogger "github.com/yourusername/seatlock/internal/platform/logger"
	"github.com/yourusername/seatlock/internal/platform/metrics"
	"github.com/yourusername/seatlock/internal/queue"
	"github.com/yourusername/seatlock/internal/reservation"
	"github.com/yourusername/seatlock/internal/storage/memory"
	"github.com/yourusername/seatlock/internal/storage/postgres"
	seatlockhttp "github.com/yourusername/seatlock/internal/transport/http"
)

// demoEventID is the single seeded event this service runs with. A
// multi-event system would add an events API/table; kept to one event
// here to keep the demo focused on the concurrency/locking story.
const demoEventID = "demo-event"

func main() {
	cfg := config.Load()
	logger := applogger.New(cfg.LogLevel)
	slog.SetDefault(logger)

	eventStore, orderStore, closeStorage, err := buildStorage(cfg, logger)
	if err != nil {
		logger.Error("failed to initialize storage", "error", err)
		os.Exit(1)
	}
	defer closeStorage()

	if err := seedDemoEventIfNeeded(eventStore, cfg, logger); err != nil {
		logger.Error("failed to seed demo event", "error", err)
		os.Exit(1)
	}

	lockManager := locking.NewInMemoryLockManager(eventStore)
	payments := payment.NewMockProcessor()
	svc := reservation.NewService(lockManager, eventStore, orderStore, payments, cfg.HoldTTL,
		reservation.WithLogger(logger))

	reg := metrics.NewRegistry()
	seatsExpiredTotal := reg.Counter("seatlock_seats_expired_total", "Total seats released by the expiry worker")

	limiter := queue.NewPerKeyLimiter(cfg.RateLimitCapacity, cfg.RateLimitRefillPerSec)
	waitingRoom := queue.NewWaitingRoom(cfg.WaitingRoomCapacity)

	handlers := seatlockhttp.NewHandlers(svc, logger)
	router := seatlockhttp.NewRouter(handlers, limiter, waitingRoom, logger)

	mux := http.NewServeMux()
	mux.Handle("/", router)
	mux.Handle("/metrics", reg.Handler())

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// ctx is cancelled on SIGINT/SIGTERM, and is the single source of truth
	// both the HTTP server's shutdown and the expiry worker's Run loop key
	// off of, so a single Ctrl+C (or `docker stop`) cleanly stops both.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	worker := expiry.NewWorker(eventStore, lockManager, cfg.ExpiryScanInterval,
		expiry.WithLogger(logger),
		expiry.WithOnExpired(func(seat *domain.Seat) { seatsExpiredTotal.Inc() }),
	)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		worker.Run(ctx)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		logger.Info("http server listening", "addr", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http server error", "error", err)
		}
	}()

	<-ctx.Done()
	logger.Info("shutdown signal received, draining in-flight requests")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("error during http server shutdown", "error", err)
	}

	wg.Wait() // wait for both the HTTP server goroutine and the expiry worker to fully stop
	logger.Info("shutdown complete")
}

// buildStorage selects in-memory or Postgres-backed storage based on
// whether DATABASE_URL is configured. Both branches return the same
// interface types (locking.EventStore, reservation.OrderStore), so
// everything constructed after this point is identical regardless of
// which backend is active -- that's the payoff of the interface-first
// design established in phase 2.
func buildStorage(cfg config.Config, logger *slog.Logger) (locking.EventStore, reservation.OrderStore, func(), error) {
	if cfg.DatabaseURL == "" {
		logger.Info("DATABASE_URL not set, using in-memory storage")
		return memory.NewEventStore(), memory.NewOrderStore(), func() {}, nil
	}

	logger.Info("connecting to Postgres")
	db, err := postgres.Connect(cfg.DatabaseURL)
	if err != nil {
		return nil, nil, nil, err
	}
	closeFn := func() {
		if err := db.Close(); err != nil {
			logger.Error("error closing database connection", "error", err)
		}
	}
	return postgres.NewSeatStore(db), postgres.NewOrderStore(db), closeFn, nil
}

// seedDemoEventIfNeeded seeds a demo event's seats exactly once (safe to
// call on every startup): if seats for demoEventID already exist -- which
// they will on every restart against a persistent Postgres database --
// seeding is skipped so a redeploy doesn't stomp on real sold/held seats.
func seedDemoEventIfNeeded(store locking.EventStore, cfg config.Config, logger *slog.Logger) error {
	existing, err := store.ListSeatsByEvent(demoEventID)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		logger.Info("demo event already seeded, skipping", "seat_count", len(existing))
		return nil
	}

	ev, err := domain.NewEvent(demoEventID, "SeatLock Demo Concert", "Main Hall", time.Now().Add(30*24*time.Hour),
		cfg.DemoEventSeatCount, cfg.DemoEventSeatsPerRow)
	if err != nil {
		return err
	}
	for _, seat := range ev.Seats {
		if err := store.SaveSeat(seat); err != nil {
			return err
		}
	}
	logger.Info("seeded demo event", "event_id", demoEventID, "seat_count", cfg.DemoEventSeatCount)
	return nil
}

// Package postgres provides Postgres-backed implementations of the
// locking.EventStore and reservation.OrderStore interfaces -- the phase-6
// replacement for internal/storage/memory. Swapping storage backends is a
// one-line change in cmd/api/main.go's dependency wiring; nothing in
// internal/locking, internal/reservation, or internal/domain needs to
// change, which is the entire point of depending on interfaces rather
// than concrete types in those packages.
//
// Requires a Postgres driver. This package is written against
// database/sql with the pgx stdlib driver:
//
//	go get github.com/jackc/pgx/v5/stdlib
//
// This sandbox has no network access, so that dependency could not be
// fetched or verified here -- run `go mod tidy` after unzipping this
// project on a machine with network access before building this package.
package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
)

// SeatStore implements locking.EventStore against a Postgres `seats` table
// (see deploy/migrations/0001_init.sql).
type SeatStore struct {
	db *sql.DB
}

// NewSeatStore builds a SeatStore. The caller owns the *sql.DB's lifecycle
// (creation and Close).
func NewSeatStore(db *sql.DB) *SeatStore {
	return &SeatStore{db: db}
}

// Note: the locking.EventStore interface predates context-threading (it
// was designed in phase 2 against an in-memory store where context is
// irrelevant), so these methods use context.Background() internally. A
// follow-up would extend EventStore's methods to accept a context.Context
// end-to-end from the HTTP handler down; noted here rather than done
// silently so the limitation is visible.

// GetSeat implements locking.EventStore.
func (s *SeatStore) GetSeat(eventID, seatID string) (*domain.Seat, error) {
	row := s.db.QueryRowContext(context.Background(), `
		SELECT id, event_id, label, state, holder_id, locked_at, expires_at
		FROM seats
		WHERE event_id = $1 AND id = $2`, eventID, seatID)

	seat, err := scanSeat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: event=%s seat=%s", locking.ErrSeatNotFound, eventID, seatID)
	}
	return seat, err
}

// SaveSeat implements locking.EventStore. Upserts on primary key.
func (s *SeatStore) SaveSeat(seat *domain.Seat) error {
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO seats (id, event_id, label, state, holder_id, locked_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET
			state = EXCLUDED.state,
			holder_id = EXCLUDED.holder_id,
			locked_at = EXCLUDED.locked_at,
			expires_at = EXCLUDED.expires_at`,
		seat.ID, seat.EventID, seat.Label, stateToString(seat.State),
		seat.HolderID, nullableTime(seat.LockedAt), nullableTime(seat.ExpiresAt),
	)
	if err != nil {
		return fmt.Errorf("saving seat %s: %w", seat.ID, err)
	}
	return nil
}

// ListLockedSeats implements locking.EventStore.
func (s *SeatStore) ListLockedSeats() ([]*domain.Seat, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT id, event_id, label, state, holder_id, locked_at, expires_at
		FROM seats
		WHERE state = 'locked'`)
	if err != nil {
		return nil, fmt.Errorf("listing locked seats: %w", err)
	}
	defer rows.Close()
	return scanSeats(rows)
}

// ListSeatsByEvent implements locking.EventStore.
func (s *SeatStore) ListSeatsByEvent(eventID string) ([]*domain.Seat, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT id, event_id, label, state, holder_id, locked_at, expires_at
		FROM seats
		WHERE event_id = $1`, eventID)
	if err != nil {
		return nil, fmt.Errorf("listing seats for event %s: %w", eventID, err)
	}
	defer rows.Close()
	return scanSeats(rows)
}

var _ locking.EventStore = (*SeatStore)(nil) // compile-time interface check

// --- scanning / conversion helpers ---------------------------------------

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSeat(row rowScanner) (*domain.Seat, error) {
	var (
		seat            domain.Seat
		state           string
		lockedAt        sql.NullTime
		expiresAt       sql.NullTime
	)
	if err := row.Scan(&seat.ID, &seat.EventID, &seat.Label, &state, &seat.HolderID, &lockedAt, &expiresAt); err != nil {
		return nil, err
	}
	seat.State = stringToState(state)
	if lockedAt.Valid {
		seat.LockedAt = lockedAt.Time
	}
	if expiresAt.Valid {
		seat.ExpiresAt = expiresAt.Time
	}
	return &seat, nil
}

func scanSeats(rows *sql.Rows) ([]*domain.Seat, error) {
	var seats []*domain.Seat
	for rows.Next() {
		seat, err := scanSeat(rows)
		if err != nil {
			return nil, err
		}
		seats = append(seats, seat)
	}
	return seats, rows.Err()
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func stateToString(s domain.SeatState) string {
	return s.String()
}

func stringToState(s string) domain.SeatState {
	switch s {
	case "available":
		return domain.SeatAvailable
	case "locked":
		return domain.SeatLocked
	case "reserved":
		return domain.SeatReserved
	case "paid":
		return domain.SeatPaid
	case "expired":
		return domain.SeatExpired
	default:
		return domain.SeatAvailable
	}
}

// marshalSeatIDs / unmarshalSeatIDs are used by OrderStore (order_repo.go)
// but declared here alongside the other (de)serialization helpers for
// this package.
func marshalSeatIDs(ids []string) ([]byte, error) {
	return json.Marshal(ids)
}

func unmarshalSeatIDs(data []byte) ([]string, error) {
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil, err
	}
	return ids, nil
}

package domain

import (
	"fmt"
	"sort"
	"time"
)

// Event is the aggregate root for a sellable event (e.g. a concert). It
// owns the collection of Seats that belong to it.
//
// Event is a plain in-memory representation used by the domain and by
// unit tests. The reservation service (internal/reservation) is what
// coordinates concurrent access to an Event's seats via the locking
// layer; Event itself makes no concurrency guarantees.
type Event struct {
	ID        string
	Name      string
	Venue     string
	StartsAt  time.Time
	Seats     map[string]*Seat // seatID -> Seat
}

// NewEvent creates an Event with `seatCount` seats pre-generated, labeled
// A1, A2, ... using a simple row/seat numbering scheme (rows of `perRow`
// seats). This is a convenience constructor for tests and seeding demo
// data; production code will likely load seats from a repository instead.
func NewEvent(id, name, venue string, startsAt time.Time, seatCount, perRow int) (*Event, error) {
	if seatCount <= 0 {
		return nil, fmt.Errorf("seatCount must be positive, got %d", seatCount)
	}
	if perRow <= 0 {
		return nil, fmt.Errorf("perRow must be positive, got %d", perRow)
	}

	ev := &Event{
		ID:       id,
		Name:     name,
		Venue:    venue,
		StartsAt: startsAt,
		Seats:    make(map[string]*Seat, seatCount),
	}

	rowLetter := 'A'
	seatInRow := 1
	for i := 0; i < seatCount; i++ {
		if seatInRow > perRow {
			rowLetter++
			seatInRow = 1
		}
		label := fmt.Sprintf("%c%d", rowLetter, seatInRow)
		seatID := fmt.Sprintf("%s-%s", id, label)
		ev.Seats[seatID] = NewSeat(seatID, id, label)
		seatInRow++
	}

	return ev, nil
}

// Seat looks up a seat by ID, returning (seat, true) if found.
func (e *Event) Seat(seatID string) (*Seat, bool) {
	s, ok := e.Seats[seatID]
	return s, ok
}

// AvailableSeatIDs returns the IDs of all currently Available seats, sorted
// for deterministic output (useful for tests and for stable API responses).
func (e *Event) AvailableSeatIDs() []string {
	ids := make([]string, 0, len(e.Seats))
	for id, s := range e.Seats {
		if s.State == SeatAvailable {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// SeatCountByState returns how many seats are currently in each state.
// Handy for dashboards/metrics and for asserting invariants in tests
// (e.g. "total seats sold + available + locked == capacity").
func (e *Event) SeatCountByState() map[SeatState]int {
	counts := make(map[SeatState]int)
	for _, s := range e.Seats {
		counts[s.State]++
	}
	return counts
}

// Capacity returns the total number of seats belonging to the event.
func (e *Event) Capacity() int {
	return len(e.Seats)
}

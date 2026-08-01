package queue

import (
	"context"
	"errors"
)

// ErrWaitingRoomFull is returned by TryEnter when the waiting room is at
// capacity and the caller asked for a non-blocking attempt.
var ErrWaitingRoomFull = errors.New("waiting room is full")

// WaitingRoom caps the number of requests actively being processed by the
// reservation service at once. Extra requests either queue (Enter, which
// blocks until a slot frees up or the context is cancelled) or are
// rejected immediately (TryEnter), depending on what the caller needs.
//
// Modeled as a buffered channel used as a counting semaphore: acquiring a
// slot is sending into the channel, releasing is receiving from it. This
// is idiomatic Go and avoids reimplementing semaphore logic by hand with a
// mutex + condition variable.
type WaitingRoom struct {
	slots chan struct{}
}

// NewWaitingRoom creates a waiting room that admits at most `capacity`
// concurrent holders.
func NewWaitingRoom(capacity int) *WaitingRoom {
	if capacity <= 0 {
		capacity = 1
	}
	return &WaitingRoom{slots: make(chan struct{}, capacity)}
}

// Ticket represents an admitted slot. Callers MUST call Leave when done,
// typically via `defer ticket.Leave()`.
type Ticket struct {
	room *WaitingRoom
}

// Leave releases the slot back to the waiting room.
func (t *Ticket) Leave() {
	<-t.room.slots
}

// Enter blocks until a slot is available or ctx is cancelled/times out.
// This is the path used by an HTTP handler that's willing to hold the
// connection open briefly during a burst (e.g. behind a short client-side
// timeout with a "you're in the queue" response on the frontend).
func (r *WaitingRoom) Enter(ctx context.Context) (*Ticket, error) {
	select {
	case r.slots <- struct{}{}:
		return &Ticket{room: r}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TryEnter attempts to grab a slot without blocking. Used when the caller
// wants to fail fast (e.g. respond "please retry" immediately) rather than
// queue.
func (r *WaitingRoom) TryEnter() (*Ticket, error) {
	select {
	case r.slots <- struct{}{}:
		return &Ticket{room: r}, nil
	default:
		return nil, ErrWaitingRoomFull
	}
}

// Occupied reports how many slots are currently in use. Useful for
// exposing queue depth via metrics/status endpoints.
func (r *WaitingRoom) Occupied() int {
	return len(r.slots)
}

// Capacity reports the waiting room's total slot count.
func (r *WaitingRoom) Capacity() int {
	return cap(r.slots)
}

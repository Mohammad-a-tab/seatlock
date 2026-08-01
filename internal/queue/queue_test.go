package queue_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yourusername/seatlock/internal/queue"
)

func TestTokenBucket_AllowsBurstUpToCapacity(t *testing.T) {
	b := queue.NewTokenBucket(5, 1) // capacity 5, refill 1/sec

	for i := 0; i < 5; i++ {
		if !b.Allow() {
			t.Fatalf("expected token %d to be allowed", i)
		}
	}
	if b.Allow() {
		t.Fatal("expected 6th immediate request to be denied")
	}
}

func TestTokenBucket_RefillsOverTime(t *testing.T) {
	b := queue.NewTokenBucket(1, 100) // capacity 1, refills fast (100/sec)

	if !b.Allow() {
		t.Fatal("expected first request to be allowed")
	}
	if b.Allow() {
		t.Fatal("expected immediate second request to be denied")
	}

	time.Sleep(20 * time.Millisecond) // ~2 tokens worth at 100/sec

	if !b.Allow() {
		t.Fatal("expected request after refill window to be allowed")
	}
}

func TestTokenBucket_ConcurrentUse(t *testing.T) {
	b := queue.NewTokenBucket(50, 0) // no refill, exactly 50 tokens total

	var allowed int64
	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if b.Allow() {
				atomic.AddInt64(&allowed, 1)
			}
		}()
	}
	wg.Wait()

	if allowed != 50 {
		t.Fatalf("expected exactly 50 allowed requests out of 500 contenders, got %d", allowed)
	}
}

func TestPerKeyLimiter_IsolatesKeys(t *testing.T) {
	l := queue.NewPerKeyLimiter(1, 0)

	if !l.Allow("client-a") {
		t.Fatal("expected client-a's first request to be allowed")
	}
	if l.Allow("client-a") {
		t.Fatal("expected client-a's second request to be denied")
	}
	if !l.Allow("client-b") {
		t.Fatal("client-b should have its own independent budget")
	}
}

func TestWaitingRoom_CapsConcurrency(t *testing.T) {
	room := queue.NewWaitingRoom(2)

	t1, err := room.TryEnter()
	if err != nil {
		t.Fatalf("unexpected error entering: %v", err)
	}
	t2, err := room.TryEnter()
	if err != nil {
		t.Fatalf("unexpected error entering: %v", err)
	}

	if _, err := room.TryEnter(); err != queue.ErrWaitingRoomFull {
		t.Fatalf("expected ErrWaitingRoomFull, got %v", err)
	}

	t1.Leave()
	t3, err := room.TryEnter()
	if err != nil {
		t.Fatalf("expected a slot to free up after Leave, got error: %v", err)
	}

	t2.Leave()
	t3.Leave()
}

func TestWaitingRoom_EnterBlocksUntilSlotFreesOrContextCancelled(t *testing.T) {
	room := queue.NewWaitingRoom(1)
	ticket, _ := room.TryEnter()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	_, err := room.Enter(ctx)
	if err == nil {
		t.Fatal("expected Enter to block and time out while the only slot is held")
	}

	ticket.Leave()

	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if _, err := room.Enter(ctx2); err != nil {
		t.Fatalf("expected Enter to succeed once a slot freed up, got: %v", err)
	}
}

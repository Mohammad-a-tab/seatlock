// Package integration exercises the full stack -- HTTP handlers, the
// reservation service, locking, and in-memory storage -- wired together
// exactly as cmd/api/main.go wires them, but driven through
// httptest.NewServer instead of a real network listener. This is the
// highest-confidence test in the project: if this passes, the pieces are
// correctly wired together, not just correct in isolation.
package integration_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yourusername/seatlock/internal/domain"
	"github.com/yourusername/seatlock/internal/locking"
	"github.com/yourusername/seatlock/internal/payment"
	"github.com/yourusername/seatlock/internal/queue"
	"github.com/yourusername/seatlock/internal/reservation"
	"github.com/yourusername/seatlock/internal/storage/memory"
	seatlockhttp "github.com/yourusername/seatlock/internal/transport/http"
)

const eventID = "e1"

// discardLogger returns a logger that swallows output, keeping test runs
// quiet while still giving the middleware/handlers a non-nil *slog.Logger
// to call methods on.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestServer(t *testing.T, seatCount int) *httptest.Server {
	t.Helper()

	ev, err := domain.NewEvent(eventID, "Integration Test Concert", "Main Hall", time.Now(), seatCount, 10)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	eventStore := memory.NewEventStore()
	eventStore.SeedEvent(ev)

	lockManager := locking.NewInMemoryLockManager(eventStore)
	orderStore := memory.NewOrderStore()
	payments := payment.NewMockProcessor()
	svc := reservation.NewService(lockManager, eventStore, orderStore, payments, 5*time.Minute)

	limiter := queue.NewPerKeyLimiter(1000, 1000) // effectively unlimited for this test
	waitingRoom := queue.NewWaitingRoom(500)

	handlers := seatlockhttp.NewHandlers(svc, nil)
	router := seatlockhttp.NewRouter(handlers, limiter, waitingRoom, discardLogger())

	return httptest.NewServer(router)
}

func postJSON(t *testing.T, url string, body any, headers map[string]string) (*http.Response, map[string]any) {
	t.Helper()

	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()

	var decoded map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	return resp, decoded
}

func getJSON(t *testing.T, url string) (*http.Response, map[string]any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("get request: %v", err)
	}
	defer resp.Body.Close()

	var decoded map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&decoded)
	return resp, decoded
}

// TestFullCheckoutFlow drives an order through every state via real HTTP
// requests: list seats -> create order -> confirm -> pay -> verify seat
// is Paid.
func TestFullCheckoutFlow(t *testing.T) {
	server := newTestServer(t, 5)
	defer server.Close()

	resp, body := getJSON(t, server.URL+"/events/"+eventID+"/seats")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET seats: expected 200, got %d (%v)", resp.StatusCode, body)
	}
	seatIDs, ok := body["available_seat_ids"].([]any)
	if !ok || len(seatIDs) == 0 {
		t.Fatalf("expected available seats, got %v", body)
	}
	seatID := seatIDs[0].(string)

	resp, body = postJSON(t, server.URL+"/events/"+eventID+"/orders",
		map[string]any{"user_id": "user-1", "seat_ids": []string{seatID}},
		map[string]string{"Idempotency-Key": "test-key-1"},
	)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create order: expected 201, got %d (%v)", resp.StatusCode, body)
	}
	orderID := body["id"].(string)
	if body["state"] != "pending" {
		t.Fatalf("expected pending order, got %v", body["state"])
	}

	resp, body = postJSON(t, fmt.Sprintf("%s/orders/%s/confirm", server.URL, orderID), nil, nil)
	if resp.StatusCode != http.StatusOK || body["state"] != "confirmed" {
		t.Fatalf("confirm order: expected 200/confirmed, got %d/%v", resp.StatusCode, body)
	}

	resp, body = postJSON(t, fmt.Sprintf("%s/orders/%s/pay", server.URL, orderID), nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pay order: expected 200, got %d (%v)", resp.StatusCode, body)
	}
	order, ok := body["order"].(map[string]any)
	if !ok || order["state"] != "paid" {
		t.Fatalf("expected paid order, got %v", body)
	}
}

// TestConcurrentCheckout_NoDoubleBooking is the end-to-end version of the
// concurrency proof in internal/locking/manager_test.go: many real HTTP
// clients race to buy the SAME seat, and exactly one must receive a 201.
// This is the strongest evidence for the resume claim "no seat is ever
// sold twice, even under concurrent load" -- it goes through the actual
// HTTP handlers, JSON encoding, middleware chain, and service layer, not
// just the locking package in isolation.
func TestConcurrentCheckout_NoDoubleBooking(t *testing.T) {
	server := newTestServer(t, 1)
	defer server.Close()

	_, body := getJSON(t, server.URL+"/events/"+eventID+"/seats")
	seatIDs := body["available_seat_ids"].([]any)
	seatID := seatIDs[0].(string)

	const contenders = 100
	var successCount int64
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			resp, _ := postJSON(t, server.URL+"/events/"+eventID+"/orders",
				map[string]any{"user_id": fmt.Sprintf("user-%d", i), "seat_ids": []string{seatID}},
				nil, // no idempotency key: each is a genuinely distinct attempt
			)
			if resp.StatusCode == http.StatusCreated {
				atomic.AddInt64(&successCount, 1)
			}
		}(i)
	}

	close(start)
	wg.Wait()

	if successCount != 1 {
		t.Fatalf("expected exactly 1 successful order out of %d concurrent HTTP requests for the same seat, got %d",
			contenders, successCount)
	}
}

// TestHealthz proves the health endpoint works, useful as a smoke test
// wired into CI/uptime checks.
func TestHealthz(t *testing.T) {
	server := newTestServer(t, 1)
	defer server.Close()

	resp, body := getJSON(t, server.URL+"/healthz")
	if resp.StatusCode != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("expected 200/ok, got %d/%v", resp.StatusCode, body)
	}
}

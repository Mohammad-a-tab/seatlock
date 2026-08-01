// Command load is a small, dependency-free load-testing tool for a
// running SeatLock instance. It exists to prove -- against the real
// binary, over a real network connection, not just in Go's in-process
// test runner -- that concurrent checkout attempts for the same seat
// never result in more than one success.
//
// Usage:
//
//	go run ./test/load -addr http://localhost:8080 -event demo-event -contenders 200
//
// Run `make run` (or `docker compose up` from deploy/) in one terminal,
// then this tool in another.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	addr := flag.String("addr", "http://localhost:8080", "base URL of a running seatlock instance")
	eventID := flag.String("event", "demo-event", "event ID to contend for")
	contenders := flag.Int("contenders", 200, "number of concurrent checkout attempts for the SAME seat")
	flag.Parse()

	client := &http.Client{Timeout: 10 * time.Second}

	seatID, err := pickASeat(client, *addr, *eventID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error fetching an available seat:", err)
		os.Exit(1)
	}
	fmt.Printf("targeting seat %q on event %q with %d concurrent contenders...\n", seatID, *eventID, *contenders)

	var (
		successCount int64
		conflictCount int64
		otherErrCount int64
		wg           sync.WaitGroup
	)
	start := make(chan struct{})
	results := make(chan int, *contenders)

	for i := 0; i < *contenders; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			status, err := attemptOrder(client, *addr, *eventID, seatID, fmt.Sprintf("load-user-%d", i))
			if err != nil {
				results <- -1
				return
			}
			results <- status
		}(i)
	}

	startTime := time.Now()
	close(start)

	go func() {
		wg.Wait()
		close(results)
	}()

	for status := range results {
		switch {
		case status == http.StatusCreated:
			atomic.AddInt64(&successCount, 1)
		case status == http.StatusConflict:
			atomic.AddInt64(&conflictCount, 1)
		default:
			atomic.AddInt64(&otherErrCount, 1)
		}
	}
	elapsed := time.Since(startTime)

	fmt.Println()
	fmt.Println("=== Results ===")
	fmt.Printf("contenders:        %d\n", *contenders)
	fmt.Printf("successful orders: %d  (expected: exactly 1)\n", successCount)
	fmt.Printf("conflicts (409):   %d  (expected losers of the race)\n", conflictCount)
	fmt.Printf("other errors:      %d\n", otherErrCount)
	fmt.Printf("elapsed:           %s\n", elapsed)
	fmt.Println()

	if successCount == 1 {
		fmt.Println("PASS: exactly one contender won the seat. No double-booking under concurrent load.")
		os.Exit(0)
	}
	fmt.Printf("FAIL: expected exactly 1 successful order, got %d. Double-booking or an unexpected error occurred.\n", successCount)
	os.Exit(1)
}

func pickASeat(client *http.Client, addr, eventID string) (string, error) {
	resp, err := client.Get(fmt.Sprintf("%s/events/%s/seats", addr, eventID))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var body struct {
		AvailableSeatIDs []string `json:"available_seat_ids"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", err
	}
	if len(body.AvailableSeatIDs) == 0 {
		return "", fmt.Errorf("no available seats for event %s (has it already sold out? restart the service to reseed)", eventID)
	}
	return body.AvailableSeatIDs[0], nil
}

func attemptOrder(client *http.Client, addr, eventID, seatID, userID string) (int, error) {
	payload, _ := json.Marshal(map[string]any{
		"user_id":  userID,
		"seat_ids": []string{seatID},
	})

	req, err := http.NewRequest(http.MethodPost,
		fmt.Sprintf("%s/events/%s/orders", addr, eventID), bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

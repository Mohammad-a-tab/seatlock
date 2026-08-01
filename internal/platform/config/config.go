// Package config loads application configuration from environment
// variables, with sane defaults so the service runs out of the box in
// development without any .env file.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds every tunable of the service.
type Config struct {
	HTTPAddr string

	// HoldTTL is how long a locked seat (and the order covering it) stays
	// valid before the expiry worker reclaims it.
	HoldTTL time.Duration

	// ExpiryScanInterval is how often the expiry worker scans for timed
	// out holds.
	ExpiryScanInterval time.Duration

	// RateLimitCapacity / RateLimitRefillPerSec configure the per-client
	// token bucket (see internal/queue).
	RateLimitCapacity    float64
	RateLimitRefillPerSec float64

	// WaitingRoomCapacity caps concurrent in-flight reservation-critical
	// requests (see internal/queue.WaitingRoom).
	WaitingRoomCapacity int

	LogLevel string

	// DatabaseURL, if set, selects the Postgres-backed storage
	// implementation (phase 6) instead of the in-memory one. Empty means
	// "run with in-memory storage" -- convenient for local development
	// and for running this project without standing up Postgres first.
	DatabaseURL string

	// DemoEventSeatCount / DemoEventSeatsPerRow control the demo event
	// seeded at startup when running with in-memory storage.
	DemoEventSeatCount  int
	DemoEventSeatsPerRow int
}

// Load reads configuration from the environment, falling back to defaults.
func Load() Config {
	return Config{
		HTTPAddr:              getEnv("HTTP_ADDR", ":8080"),
		HoldTTL:               getDurationEnv("HOLD_TTL", 5*time.Minute),
		ExpiryScanInterval:    getDurationEnv("EXPIRY_SCAN_INTERVAL", 10*time.Second),
		RateLimitCapacity:     getFloatEnv("RATE_LIMIT_CAPACITY", 20),
		RateLimitRefillPerSec: getFloatEnv("RATE_LIMIT_REFILL_PER_SEC", 5),
		WaitingRoomCapacity:   getIntEnv("WAITING_ROOM_CAPACITY", 200),
		LogLevel:              getEnv("LOG_LEVEL", "info"),
		DatabaseURL:           os.Getenv("DATABASE_URL"),
		DemoEventSeatCount:    getIntEnv("DEMO_EVENT_SEAT_COUNT", 100),
		DemoEventSeatsPerRow:  getIntEnv("DEMO_EVENT_SEATS_PER_ROW", 10),
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getDurationEnv(key string, fallback time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func getFloatEnv(key string, fallback float64) float64 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fallback
	}
	return f
}

func getIntEnv(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}

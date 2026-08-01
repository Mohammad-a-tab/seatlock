// Package queue implements traffic-shaping primitives for handling a
// burst of demand when an event goes on sale: a token-bucket rate limiter
// and a waiting-room admission gate.
package queue

import (
	"sync"
	"time"
)

// TokenBucket is a classic token-bucket rate limiter: capacity tokens are
// available up front, and refill at refillRate tokens/second. Allow()
// consumes one token if available.
//
// Implemented with a lazily-computed refill (based on elapsed wall-clock
// time since the last call) rather than a background goroutine ticking
// down a channel -- this avoids leaking a goroutine per limiter instance
// and makes the limiter trivially safe to garbage-collect.
type TokenBucket struct {
	mu         sync.Mutex
	capacity   float64
	tokens     float64
	refillRate float64 // tokens per second
	lastRefill time.Time
	now        func() time.Time
}

// NewTokenBucket creates a limiter that allows bursts up to `capacity` and
// steadily refills at `refillRate` tokens per second.
func NewTokenBucket(capacity float64, refillRate float64) *TokenBucket {
	return &TokenBucket{
		capacity:   capacity,
		tokens:     capacity,
		refillRate: refillRate,
		lastRefill: time.Now(),
		now:        time.Now,
	}
}

// Allow reports whether a request may proceed right now, consuming one
// token if so. Safe for concurrent use.
func (b *TokenBucket) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.refill()

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// refill must be called with b.mu held.
func (b *TokenBucket) refill() {
	now := b.now()
	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed <= 0 {
		return
	}
	b.tokens += elapsed * b.refillRate
	if b.tokens > b.capacity {
		b.tokens = b.capacity
	}
	b.lastRefill = now
}

// PerKeyLimiter provides one independent TokenBucket per key (e.g. per
// client IP or per API key), so one noisy client can't consume another's
// budget. Buckets are created lazily on first use.
type PerKeyLimiter struct {
	mu         sync.Mutex
	buckets    map[string]*TokenBucket
	capacity   float64
	refillRate float64
}

// NewPerKeyLimiter builds a PerKeyLimiter where each key gets its own
// bucket with the given capacity/refill rate.
func NewPerKeyLimiter(capacity, refillRate float64) *PerKeyLimiter {
	return &PerKeyLimiter{
		buckets:    make(map[string]*TokenBucket),
		capacity:   capacity,
		refillRate: refillRate,
	}
}

// Allow reports whether the given key may proceed right now.
func (l *PerKeyLimiter) Allow(key string) bool {
	l.mu.Lock()
	b, ok := l.buckets[key]
	if !ok {
		b = NewTokenBucket(l.capacity, l.refillRate)
		l.buckets[key] = b
	}
	l.mu.Unlock()

	return b.Allow()
}

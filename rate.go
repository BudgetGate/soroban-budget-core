package main

import (
	"context"
	"sync"
	"time"
)

// rateLimiter spaces RPC requests to at most rps per second. It is safe for concurrent use:
// each caller reserves the next free slot and waits for it. A nil limiter means no limit.
type rateLimiter struct {
	interval time.Duration
	mu       sync.Mutex
	next     time.Time
	now      func() time.Time
	sleep    func(context.Context, time.Duration) error
}

// newRateLimiter returns a limiter for rps requests per second, or nil when rps is 0.
func newRateLimiter(rps float64) *rateLimiter {
	if rps <= 0 {
		return nil
	}
	interval := time.Duration(float64(time.Second) / rps)
	if interval < 0 {
		interval = 0
	}
	return &rateLimiter{interval: interval, now: time.Now, sleep: sleep}
}

// wait blocks until the caller may send its request. The first request is not delayed.
func (l *rateLimiter) wait(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	now := l.now()
	slot := now
	if !l.next.IsZero() && l.next.After(now) {
		slot = l.next
		l.next = l.next.Add(l.interval)
	} else {
		l.next = now.Add(l.interval)
	}
	l.mu.Unlock()
	if d := slot.Sub(now); d > 0 {
		return l.sleep(ctx, d)
	}
	return nil
}

type rateLimiterContextKey struct{}

// withRateLimiter attaches l to ctx so every RPC request made with ctx is rate limited.
func withRateLimiter(ctx context.Context, l *rateLimiter) context.Context {
	if l == nil {
		return ctx
	}
	return context.WithValue(ctx, rateLimiterContextKey{}, l)
}

// rateLimiterFrom returns the limiter attached to ctx, or nil.
func rateLimiterFrom(ctx context.Context) *rateLimiter {
	l, _ := ctx.Value(rateLimiterContextKey{}).(*rateLimiter)
	return l
}

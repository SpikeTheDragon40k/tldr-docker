// Package ratelimit provides a per-address token bucket with bounded memory.
package ratelimit

import (
	"net/netip"
	"sync"
	"time"
)

const (
	maxClients = 100_000 // bound memory if flooded from many addresses
	idleExpiry = 5 * time.Minute
)

// Limiter is a per-address token bucket. Only addresses are kept in memory,
// and only for as long as they are active.
type Limiter struct {
	rate, burst float64
	mu          sync.Mutex
	buckets     map[netip.Addr]*bucket
	now         func() time.Time
	done        chan struct{}
	stopOnce    sync.Once
}

type bucket struct {
	tokens float64
	last   time.Time
}

// New returns a limiter allowing rate events per second with the given burst.
// Call Stop to release its cleanup goroutine.
func New(rate, burst float64) *Limiter {
	l := &Limiter{
		rate: rate, burst: burst,
		buckets: map[netip.Addr]*bucket{},
		now:     time.Now,
		done:    make(chan struct{}),
	}
	go l.cleanup()
	return l
}

// Allow reports whether key may perform one more event now.
func (l *Limiter) Allow(key netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= maxClients {
			l.evictIdle(now, 0)
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// evictIdle drops buckets idle for longer than d. Caller holds l.mu.
func (l *Limiter) evictIdle(now time.Time, d time.Duration) {
	for k, b := range l.buckets {
		if now.Sub(b.last) >= d {
			delete(l.buckets, k)
		}
	}
}

func (l *Limiter) cleanup() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-l.done:
			return
		case <-t.C:
			l.mu.Lock()
			l.evictIdle(l.now(), idleExpiry)
			l.mu.Unlock()
		}
	}
}

// Stop ends the cleanup goroutine.
func (l *Limiter) Stop() { l.stopOnce.Do(func() { close(l.done) }) }

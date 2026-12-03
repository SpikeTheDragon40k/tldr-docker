package httpserver

import (
	"net/netip"
	"sync"
	"time"
)

// Search rate limit per client IP.
const (
	searchRate  = 5.0 // tokens per second
	searchBurst = 20.0
	maxClients  = 100_000 // bound memory if flooded from many addresses
	idleExpiry  = 5 * time.Minute
)

// rateLimiter is a per-key token bucket. Only addresses are kept in memory,
// and only for as long as they are active.
type rateLimiter struct {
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

func newRateLimiter(rate, burst float64) *rateLimiter {
	l := &rateLimiter{
		rate: rate, burst: burst,
		buckets: map[netip.Addr]*bucket{},
		now:     time.Now,
		done:    make(chan struct{}),
	}
	go l.cleanup()
	return l
}

func (l *rateLimiter) allow(key netip.Addr) bool {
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
func (l *rateLimiter) evictIdle(now time.Time, d time.Duration) {
	for k, b := range l.buckets {
		if now.Sub(b.last) >= d {
			delete(l.buckets, k)
		}
	}
}

func (l *rateLimiter) cleanup() {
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

func (l *rateLimiter) stop() { l.stopOnce.Do(func() { close(l.done) }) }

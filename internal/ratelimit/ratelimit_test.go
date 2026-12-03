package ratelimit

import (
	"net/netip"
	"testing"
	"time"
)

func TestRateLimiterRefills(t *testing.T) {
	l := New(1, 2)
	defer l.Stop()
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	a := netip.MustParseAddr("192.0.2.1")
	b := netip.MustParseAddr("192.0.2.2")
	for i, want := range []bool{true, true, false} {
		if got := l.Allow(a); got != want {
			t.Fatalf("request %d: allowed = %v, want %v", i, got, want)
		}
	}
	if !l.Allow(b) {
		t.Fatal("limit shared between clients")
	}
	now = now.Add(time.Second)
	if !l.Allow(a) || l.Allow(a) {
		t.Fatal("refill wrong")
	}
	now = now.Add(idleExpiry)
	l.mu.Lock()
	l.evictIdle(now, idleExpiry)
	n := len(l.buckets)
	l.mu.Unlock()
	if n != 0 {
		t.Errorf("%d idle buckets kept", n)
	}
}

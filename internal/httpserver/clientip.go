package httpserver

import (
	"net/http"
	"net/netip"
	"strings"
)

// clientIP finds the client address of a request. X-Forwarded-For is only
// believed when the direct peer is a trusted proxy; it is then walked from
// the right, skipping trusted proxies, so clients cannot spoof it.
type clientIP struct {
	trusted []netip.Prefix
}

func (c clientIP) isTrusted(a netip.Addr) bool {
	for _, p := range c.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (c clientIP) of(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr := ap.Addr().Unmap()
	if len(c.trusted) == 0 || !c.isTrusted(addr) {
		return addr
	}
	hops := r.Header.Values("X-Forwarded-For")
	for i := len(hops) - 1; i >= 0; i-- {
		parts := strings.Split(hops[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			a, err := netip.ParseAddr(strings.TrimSpace(parts[j]))
			if err != nil {
				return addr // malformed: stop at the last trusted hop
			}
			a = a.Unmap()
			if !c.isTrusted(a) {
				return a
			}
			addr = a
		}
	}
	return addr
}

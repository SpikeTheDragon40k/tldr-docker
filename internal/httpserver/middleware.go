package httpserver

import (
	"net/http"
	"strings"
)

// Content-Security-Policy for every response: same-origin scripts, styles
// and fetches only, no inline code, no third-party origins, no framing.
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

const permissionsPolicy = "accelerometer=(), camera=(), geolocation=(), gyroscope=(), " +
	"magnetometer=(), microphone=(), payment=(), usb=(), interest-cohort=()"

// secure adds security headers, rejects request bodies and recovers panics.
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", permissionsPolicy)
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")

		// Every route is GET/HEAD: there is never a body to read.
		if r.ContentLength > 0 || len(r.TransferEncoding) > 0 {
			http.Error(w, "request body not allowed", http.StatusRequestEntityTooLarge)
			return
		}
		if len(r.URL.RawQuery) > 1024 {
			http.Error(w, "query string too long", http.StatusRequestURITooLong)
			return
		}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic serving request", "path", r.URL.Path, "panic", v)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		if strings.HasPrefix(r.URL.Path, s.cfg.BasePath+"api/") {
			// Read-only public data without cookies: safe to share cross-origin.
			h.Set("Access-Control-Allow-Origin", "*")
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimited applies the per-client rate limit to a handler.
func (s *Server) rateLimited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.limiter.allow(s.ips.of(r)) {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

package middleware

import (
	"net/http"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/SporadicLemon/aisles-api/internal/platform/httpjson"
)

const idleTimeout = 10 * time.Minute

type bucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// IPLimiter is a token bucket per IP address. Buckets idle for more than 10 minutes are
// forgotten, so memory stays bounded by the number of recent callers.
type IPLimiter struct {
	mu        sync.Mutex
	rps       rate.Limit
	burst     int
	now       func() time.Time
	buckets   map[string]*bucket
	lastSweep time.Time
}

// NewIPLimiter allows each IP rps requests a second on average, with bursts up to burst.
func NewIPLimiter(rps float64, burst int, now func() time.Time) *IPLimiter {
	return &IPLimiter{
		rps:       rate.Limit(rps),
		burst:     burst,
		now:       now,
		buckets:   make(map[string]*bucket),
		lastSweep: now(),
	}
}

// Allow reports whether ip may make a request now, and uses up a token if so.
func (l *IPLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) >= time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.lastSeen) > idleTimeout {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}
	b, found := l.buckets[ip]
	if !found {
		b = &bucket{limiter: rate.NewLimiter(l.rps, l.burst)}
		l.buckets[ip] = b
	}
	b.lastSeen = now
	return b.limiter.AllowN(now, 1)
}

// Len returns how many IPs the limiter is tracking.
func (l *IPLimiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// RateLimit refuses requests over the limit with 429 rate_limited and Retry-After: 1.
func RateLimit(l *IPLimiter, trustedHops int) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !l.Allow(limitKey(ClientIP(r, trustedHops))) {
				w.Header().Set("Retry-After", "1")
				httpjson.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Try again in a moment.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitKey groups IPv6 addresses by their /64, the block one subscriber is usually given,
// so rotating addresses inside it does not reset the limit. IPv4 addresses are used as is.
func limitKey(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is6() {
		return ip
	}
	prefix, err := addr.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return prefix.String()
}

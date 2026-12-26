package auth

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// maxLimiterClients bounds memory. Past it, clients not yet tracked share
	// one bucket rather than each getting a fresh allowance.
	maxLimiterClients = 50_000
	limiterIdle       = 10 * time.Minute
	limiterSweepEvery = time.Minute
)

// clientLimiter rate limits each client address independently, so one client
// exhausting its allowance never affects another.
type clientLimiter struct {
	limit rate.Limit
	burst int

	mu        sync.Mutex
	clients   map[netip.Addr]*clientBucket
	overflow  *rate.Limiter
	lastSweep time.Time
}

type clientBucket struct {
	limiter *rate.Limiter
	seen    time.Time
}

func newClientLimiter(limit rate.Limit, burst int) *clientLimiter {
	return &clientLimiter{limit: limit, burst: burst, clients: make(map[netip.Addr]*clientBucket), overflow: rate.NewLimiter(limit, burst)}
}

func (l *clientLimiter) allow(client netip.Addr, now time.Time) bool {
	l.mu.Lock()
	if now.Sub(l.lastSweep) >= limiterSweepEvery {
		// An idle bucket has long since refilled, so dropping it loses nothing.
		for addr, bucket := range l.clients {
			if now.Sub(bucket.seen) >= limiterIdle {
				delete(l.clients, addr)
			}
		}
		l.lastSweep = now
	}
	bucket := l.clients[client]
	if bucket == nil {
		if len(l.clients) >= maxLimiterClients {
			l.mu.Unlock()
			return l.overflow.AllowN(now, 1)
		}
		bucket = &clientBucket{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.clients[client] = bucket
	}
	bucket.seen = now
	l.mu.Unlock()
	return bucket.limiter.AllowN(now, 1)
}

func (l *clientLimiter) middleware(proxyHops int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !l.allow(clientAddr(r, proxyHops), time.Now()) {
				w.Header().Set("Retry-After", "1")
				fail(w, 429, "rate_limited")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientAddr identifies the client for rate limiting.
//
// Each trusted proxy appends the address it received the request from to
// X-Forwarded-For, so with proxyHops trusted proxies the client is the entry
// that many places from the right. Entries further left are supplied by the
// client and are ignored, which is what stops a caller from choosing its own
// bucket. With no trusted proxy, or a header shorter than expected, the
// connection's own address is used.
//
// IPv6 clients are grouped by /64 because a single host typically controls
// that whole range.
func clientAddr(r *http.Request, proxyHops int) netip.Addr {
	if proxyHops > 0 {
		entries := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if len(entries) >= proxyHops {
			if addr, err := netip.ParseAddr(strings.TrimSpace(entries[len(entries)-proxyHops])); err == nil {
				return rateLimitKey(addr)
			}
		}
	}
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return rateLimitKey(peer.Addr())
	}
	return netip.Addr{}
}

func rateLimitKey(addr netip.Addr) netip.Addr {
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if prefix, err := addr.Prefix(64); err == nil {
			return prefix.Addr()
		}
	}
	return addr
}

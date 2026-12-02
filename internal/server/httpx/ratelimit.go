package httpx

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Abhinav-DROID-NG/MSG/internal/platform/clock"
	"github.com/Abhinav-DROID-NG/MSG/internal/proto"
)

// maxBuckets bounds the limiter's memory; idle full buckets are pruned when
// it is exceeded.
const maxBuckets = 10_000

// RateLimiter is a per-key token bucket.
type RateLimiter struct {
	clk     clock.Clock
	rate    float64 // tokens per second
	burst   float64
	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter allows burst requests at once per key, refilled at
// perMinute tokens per minute.
func NewRateLimiter(clk clock.Clock, perMinute, burst int) *RateLimiter {
	return &RateLimiter{
		clk: clk, rate: float64(perMinute) / 60, burst: float64(burst),
		buckets: make(map[string]*bucket),
	}
}

// Allow takes one token for key. If none is left it returns false and the
// time until the next token.
func (l *RateLimiter) Allow(key string) (bool, time.Duration) {
	now := l.clk.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxBuckets {
			l.prune(now)
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	return false, wait
}

// prune drops buckets that have refilled completely. Callers hold mu.
func (l *RateLimiter) prune(now time.Time) {
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.last).Seconds()*l.rate >= l.burst {
			delete(l.buckets, k)
		}
	}
}

// RateLimitedError is returned when a client is over its limit.
type RateLimitedError struct{ Wait time.Duration }

// Error implements error.
func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("too many requests; retry in %s", e.Wait.Round(time.Second))
}

// Unwrap makes errors.Is(err, proto.ErrRateLimited) true.
func (e *RateLimitedError) Unwrap() error { return proto.ErrRateLimited }

// RetryAfter implements RetryAfter.
func (e *RateLimitedError) RetryAfter() time.Duration { return e.Wait }

// ClientIP returns the client address: the first entry of trustedHeader if
// it is set and present, otherwise the host part of RemoteAddr.
func ClientIP(r *http.Request, trustedHeader string) string {
	if trustedHeader != "" {
		if v := r.Header.Get(trustedHeader); v != "" {
			first, _, _ := strings.Cut(v, ",")
			if ip := strings.TrimSpace(first); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

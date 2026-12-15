package api

import (
	"net/http"
	"sync"
	"time"
)

// Limits on what can be done with mail. They live in memory: a restart resets them, which is
// fine for a single server process and keeps the abuse brake out of the database.
const (
	mailsPerUserPerHour = 50
	rateWindow          = time.Hour

	// A limiter holds at most this many keys. When it is full, a new key evicts an arbitrary
	// old one: memory stays bounded and a flood of made-up keys cannot lock real clients out.
	rateLimiterMaxKeys = 50_000
	// Expired keys are dropped at most this often: one sweep costs a pass over all keys.
	rateLimiterSweepInterval = time.Minute
)

var errTooManyMails = newError(http.StatusTooManyRequests, "too many emails, try again later")

// rateLimiter allows `limit` events per key in a sliding window.
type rateLimiter struct {
	limit  int
	window time.Duration

	mu        sync.Mutex
	hits      map[string][]time.Time
	lastSweep time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, hits: map[string][]time.Time{}}
}

// allow records n events for the key and returns true, or records nothing and returns false when
// they would exceed the limit.
func (l *rateLimiter) allow(key string, n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.lastSweep) >= rateLimiterSweepInterval {
		for k := range l.hits {
			l.expire(k, now)
		}
		l.lastSweep = now
	}
	recent := l.expire(key, now)
	if len(recent)+n > l.limit {
		return false
	}
	if len(recent) == 0 && len(l.hits) >= rateLimiterMaxKeys {
		for evicted := range l.hits {
			delete(l.hits, evicted)
			break
		}
	}
	for range n {
		recent = append(recent, now)
	}
	l.hits[key] = recent
	return true
}

// expire drops the key's events that left the window and returns the rest.
func (l *rateLimiter) expire(key string, now time.Time) []time.Time {
	recent := l.hits[key][:0]
	for _, at := range l.hits[key] {
		if now.Sub(at) < l.window {
			recent = append(recent, at)
		}
	}
	if len(recent) == 0 {
		delete(l.hits, key)
	} else {
		l.hits[key] = recent
	}
	return recent
}

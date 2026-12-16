package api

import (
	"math"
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
	// A limiter that keeps live keys never evicts one, see newKeepingRateLimiter.
	rateLimiterMaxKeys = 50_000
	// Expired keys are dropped at most this often: one sweep costs a pass over all keys.
	rateLimiterSweepInterval = time.Minute
	// A full limiter looks for expired keys this often, so that a flood of new keys does not make
	// every request pay for a sweep.
	rateLimiterFullSweepInterval = time.Second
)

var errTooManyMails = newError(http.StatusTooManyRequests, "too many emails, try again later")

// rateLimiter allows `limit` events per key in a sliding window.
type rateLimiter struct {
	limit  int
	window time.Duration
	// maxKeys is how many keys the limiter holds before it is full.
	maxKeys int
	// keepsLiveKeys makes a full limiter refuse new keys instead of evicting live ones.
	keepsLiveKeys bool

	mu        sync.Mutex
	hits      map[string][]hit
	lastSweep time.Time
	nextID    uint64
}

// hit is one event in the window. The id is never reused, so a refund finds exactly its event
// or nothing.
type hit struct {
	at time.Time
	id uint64
}

// untrackedID marks an event a full limiter let through without recording it; real ids never get
// this high.
const untrackedID = ^uint64(0)

// reservation is the one event that reserve recorded, to give back with refund.
type reservation struct {
	key string
	id  uint64
}

// isTracked is false for an event the limiter was too full to count.
func (r reservation) isTracked() bool { return r.id != untrackedID }

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, maxKeys: rateLimiterMaxKeys, hits: map[string][]hit{}}
}

// newAccountRateLimiter is for keys that exist only for real accounts. A made-up key cannot get
// in, so the number of accounts bounds the limiter and it never counts as full: a flood of
// made-up emails or addresses has no way to push an account's counter out or leave it untracked.
func newAccountRateLimiter(limit int, window time.Duration) *rateLimiter {
	l := newRateLimiter(limit, window)
	l.maxKeys = math.MaxInt
	return l
}

// newKeepingRateLimiter is for limits that guard accounts: a full limiter evicts only expired
// keys, so that a flood of made-up keys cannot push the counters of real ones out. When all keys
// are live, a new key is let through untracked: failing closed instead would let that same flood
// lock everyone out.
func newKeepingRateLimiter(limit int, window time.Duration) *rateLimiter {
	l := newRateLimiter(limit, window)
	l.keepsLiveKeys = true
	return l
}

// allow records n events for the key and returns true, or records nothing and returns false when
// they would exceed the limit.
func (l *rateLimiter) allow(key string, n int) bool {
	_, isAllowed, _ := l.take(key, n)
	return isAllowed
}

// reserve is allow for one event that can be given back; when refused it says how long until the
// key may try again.
func (l *rateLimiter) reserve(key string) (r reservation, isAllowed bool, retryAfter time.Duration) {
	id, isAllowed, retryAfter := l.take(key, 1)
	return reservation{key: key, id: id}, isAllowed, retryAfter
}

// take records n events and returns the id of the first; the others follow it. A full limiter
// that keeps live keys lets a new key through without recording it and returns untrackedID.
func (l *rateLimiter) take(key string, n int) (firstID uint64, isAllowed bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.lastSweep) >= rateLimiterSweepInterval {
		l.sweep(now)
	}
	recent := l.expire(key, now)
	if len(recent)+n > l.limit {
		// The event that has to leave the window to make room for n new ones; with n above the
		// limit there is none and no waiting helps.
		leaving := len(recent) + n - l.limit - 1
		if leaving >= len(recent) {
			return 0, false, 0
		}
		return 0, false, recent[leaving].at.Add(l.window).Sub(now)
	}
	if len(recent) == 0 && len(l.hits) >= l.maxKeys && !l.makeRoom(now) {
		return untrackedID, true, 0
	}
	firstID = l.nextID
	for range n {
		recent = append(recent, hit{at: now, id: l.nextID})
		l.nextID++
	}
	l.hits[key] = recent
	return firstID, true, 0
}

// refund takes back a reservation, for work that turned out not to count. An event that left the
// window or was evicted meanwhile is gone already, and nothing happens.
func (l *rateLimiter) refund(r reservation) {
	l.mu.Lock()
	defer l.mu.Unlock()
	hits := l.hits[r.key]
	for i, h := range hits {
		if h.id == r.id {
			hits = append(hits[:i], hits[i+1:]...)
			break
		}
	}
	if len(hits) == 0 {
		delete(l.hits, r.key)
	} else {
		l.hits[r.key] = hits
	}
}

// clear forgets the key's events, for a key whose owner proved who they are.
func (l *rateLimiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// makeRoom frees one key of a full limiter and says whether it could: expired keys go first, and
// only a limiter that does not keep live keys then evicts one.
func (l *rateLimiter) makeRoom(now time.Time) bool {
	if now.Sub(l.lastSweep) >= rateLimiterFullSweepInterval {
		l.sweep(now)
	}
	if len(l.hits) < l.maxKeys {
		return true
	}
	if l.keepsLiveKeys {
		return false
	}
	for evicted := range l.hits {
		delete(l.hits, evicted)
		break
	}
	return true
}

func (l *rateLimiter) sweep(now time.Time) {
	for k := range l.hits {
		l.expire(k, now)
	}
	l.lastSweep = now
}

// expire drops the key's events that left the window and returns the rest.
func (l *rateLimiter) expire(key string, now time.Time) []hit {
	recent := l.hits[key][:0]
	for _, h := range l.hits[key] {
		if now.Sub(h.at) < l.window {
			recent = append(recent, h)
		}
	}
	if len(recent) == 0 {
		delete(l.hits, key)
	} else {
		l.hits[key] = recent
	}
	return recent
}

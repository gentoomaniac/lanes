package api

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// lastActiveInterval is the least time between two writes of users.last_active_at for one user,
// so that an authenticated request does not write every time.
const lastActiveInterval = 5 * time.Minute

// touchTrackerCapacity bounds a touchTracker, so that a flood of keys cannot grow it.
const touchTrackerCapacity = 10_000

// touchTracker remembers, per process, when a key (a user for last_active_at, a session for
// last_used_at) was last written. After a restart the first request writes again, which is cheap
// and harmless.
type touchTracker struct {
	interval time.Duration
	now      func() time.Time

	mu        sync.Mutex
	writtenAt map[string]time.Time
}

func newTouchTracker(interval time.Duration, now func() time.Time) *touchTracker {
	return &touchTracker{interval: interval, now: now, writtenAt: map[string]time.Time{}}
}

// due says whether the key should be written now, and counts it as written if so.
func (t *touchTracker) due(key string) (time.Time, bool) {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	last, known := t.writtenAt[key]
	if known && now.Sub(last) < t.interval {
		return now, false
	}
	if !known && len(t.writtenAt) >= touchTrackerCapacity {
		t.makeRoom(now)
	}
	t.writtenAt[key] = now
	return now, true
}

// makeRoom drops the entries that are older than the interval and, if the tracker is still full,
// an arbitrary one. A lost entry only costs one extra write.
func (t *touchTracker) makeRoom(now time.Time) {
	for key, last := range t.writtenAt {
		if now.Sub(last) >= t.interval {
			delete(t.writtenAt, key)
		}
	}
	for key := range t.writtenAt {
		if len(t.writtenAt) < touchTrackerCapacity {
			return
		}
		delete(t.writtenAt, key)
	}
}

// touchLastActive notes that the user made an authenticated request (cookie session or API
// token). A failed write is only logged: it must not fail the request.
func (s *Server) touchLastActive(ctx context.Context, userID string) {
	now, due := s.lastActive.due(userID)
	if !due {
		return
	}
	if _, err := s.db.Exec(ctx, `UPDATE users SET last_active_at = $2 WHERE id = $1`, userID, now); err != nil {
		log.Warn().Err(err).Str("user", userID).Msg("recording last_active_at failed")
	}
}

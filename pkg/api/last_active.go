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

// lastActiveTracker remembers, per process, when each user's last_active_at was last written.
// After a restart the first request writes again, which is cheap and harmless.
type lastActiveTracker struct {
	interval time.Duration
	now      func() time.Time

	mu        sync.Mutex
	writtenAt map[string]time.Time
}

func newLastActiveTracker(interval time.Duration, now func() time.Time) *lastActiveTracker {
	return &lastActiveTracker{interval: interval, now: now, writtenAt: map[string]time.Time{}}
}

// due says whether the user's last_active_at should be written now, and counts it as written if so.
func (t *lastActiveTracker) due(userID string) (time.Time, bool) {
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, ok := t.writtenAt[userID]; ok && now.Sub(last) < t.interval {
		return now, false
	}
	t.writtenAt[userID] = now
	return now, true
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

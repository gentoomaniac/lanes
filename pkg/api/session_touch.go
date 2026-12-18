package api

import (
	"context"
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
)

// sessionTouchInterval is the least time between two writes of sessions.last_used_at for one
// session and process, so the session list is precise to about this much and a request does not
// write every time.
const sessionTouchInterval = 5 * time.Minute

// touchSession notes that the cookie session made an authenticated request. A token has
// api_tokens.last_used_at instead, and its request has no sessionID. A failed write is only
// logged: it must not fail the request.
func (s *Server) touchSession(r *http.Request, sessionID string) {
	if sessionID == "" {
		return
	}
	now, due := s.sessionTouches.due(sessionID)
	if !due {
		return
	}
	// NO KEY UPDATE, because rows that reference the session's id (session_oidc, oidc_logins)
	// must not be blocked; SKIP LOCKED, so that a session that a sudo rotation or a logout holds
	// is skipped instead of waited for, and the touch never joins a lock cycle. A skipped touch
	// only delays the timestamp.
	_, err := s.db.Exec(r.Context(),
		`UPDATE sessions SET last_used_at = $2, last_ip = $3
		 WHERE id IN (SELECT id FROM sessions WHERE id = $1 FOR NO KEY UPDATE SKIP LOCKED)`,
		sessionID, now, s.clientIP(r))
	if err != nil {
		log.Warn().Err(err).Msg("recording last_used_at of a session failed")
	}
}

const (
	// sessionSweepInterval is how often the expired sessions are swept.
	sessionSweepInterval = time.Hour
	// sessionSweepBatch bounds one delete, so that a long backlog does not hold a big transaction.
	sessionSweepBatch = 1000
)

// sweepExpiredSessions deletes the expired sessions and the expired second login steps now and
// then, until the server stops. The list filters on expires_at, and a login deletes a few at a
// time, but on a quiet instance rows would stay for long, with their addresses: the personal data
// lives as long as the row.
func (s *Server) sweepExpiredSessions(ctx context.Context) {
	ticker := time.NewTicker(sessionSweepInterval)
	defer ticker.Stop()
	for {
		if _, err := s.deleteExpiredSessions(ctx); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("delete expired sessions")
		}
		if _, err := s.deleteExpiredLoginChallenges(ctx); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("delete expired login challenges")
		}
		if _, err := s.deleteStaleEnrolments(ctx); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("delete stale two-step enrolments")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// deleteExpiredSessions deletes the sessions that expired more than a day ago, in bounded
// batches that skip rows a request holds locked, and returns how many.
func (s *Server) deleteExpiredSessions(ctx context.Context) (int64, error) {
	var total int64
	for {
		tag, err := s.db.Exec(ctx,
			`DELETE FROM sessions WHERE token_hash IN
			 (SELECT token_hash FROM sessions WHERE expires_at < now() - interval '1 day' LIMIT $1 FOR UPDATE SKIP LOCKED)`,
			sessionSweepBatch)
		total += tag.RowsAffected()
		if err != nil || tag.RowsAffected() < sessionSweepBatch {
			return total, err
		}
	}
}

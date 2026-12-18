package api

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// The schedule and the claim of the summary email, see "When a user is due" and "The job and
// multi-server safety" in docs/design.md. The database owns the time zone rules, so the schedule is
// one SQL predicate that takes the clock as a parameter, and the claim that picks a user is the
// statement that also locks them.

// dailySummaryNowSQL is the clock of the claim, the first parameter.
const dailySummaryNowSQL = `$1::timestamptz`

// dailySummaryLocalSQL is the wall clock of the user's zone at that time.
const dailySummaryLocalSQL = `(` + dailySummaryNowSQL + ` AT TIME ZONE daily_summary_time_zone)`

// dailySummaryDueSQL says that a user (of users, unaliased) is due at the time of $1: the hour
// has come and has not run out (6 hours, never past local midnight, because the next day has its
// own summary), the local date has none yet, the last claim is at least 12 hours ago (the guard
// of a zone that moved east, which makes the local date jump forward), and the weekday fits.
//
// The wall-clock fields are compared instead of building the instant of "today at 07:00", which
// makes DST harmless: a skipped hour is caught up when the clock jumps over it, and a repeated one
// finds daily_summary_last_date already set the second time.
//
// Only what depends on the zone sits inside the CASE: AT TIME ZONE raises an error for a zone the
// installed tzdata does not know, and a guard written as one more AND is not safe, the planner may
// evaluate the other conditions first. What does not depend on it stays outside, so that the
// partial index of users who have the summary on narrows the scan before the helper runs.
var dailySummaryDueSQL = `daily_summary AND coalesce(notification_mail_confirmed_email = email, false)
	  AND NOT deactivated AND NOT is_bot
	  AND (daily_summary_retry_at IS NULL OR daily_summary_retry_at <= ` + dailySummaryNowSQL + `)
	  AND (daily_summary_last_at IS NULL OR daily_summary_last_at <= ` + dailySummaryNowSQL + ` - interval '12 hours')
	  AND CASE WHEN daily_summary_time_zone IS NOT NULL AND daily_summary_zone_ok(daily_summary_time_zone) THEN
	        extract(hour FROM ` + dailySummaryLocalSQL + `) * 60 + extract(minute FROM ` + dailySummaryLocalSQL + `) >= daily_summary_hour * 60
	        AND extract(hour FROM ` + dailySummaryLocalSQL + `) * 60 + extract(minute FROM ` + dailySummaryLocalSQL + `) < daily_summary_hour * 60 + 360
	        AND (daily_summary_last_date IS NULL OR daily_summary_last_date < ` + dailySummaryLocalSQL + `::date)
	        AND CASE daily_summary_frequency
	              WHEN 'daily' THEN true
	              WHEN 'weekdays' THEN extract(isodow FROM ` + dailySummaryLocalSQL + `) <= 5
	              ELSE extract(isodow FROM ` + dailySummaryLocalSQL + `) = daily_summary_weekday END
	      ELSE false END`

// dailySummaryClaimSQL marks one due user as served and returns them. The claim is the "sent" mark:
// setting last_at and last_date before anything is built means two servers cannot both pick a user
// (the second finds the predicate false or the row locked), and a crash loses at most the summary
// in flight, never doubles it. The predicate is checked again on the locked row.
var dailySummaryClaimSQL = `UPDATE users u
	SET daily_summary_last_at = ` + dailySummaryNowSQL + `, daily_summary_last_date = ` + dailySummaryLocalSQL + `::date
	FROM (SELECT id, daily_summary_last_at AS prev_at, daily_summary_last_date AS prev_date
	      FROM users WHERE ` + dailySummaryDueSQL + ` ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED) due
	WHERE u.id = due.id AND ` + dailySummaryDueSQL + `
	RETURNING u.id, u.daily_summary_time_zone, u.daily_summary_last_date, due.prev_at, due.prev_date`

// dailySummaryClaim is a user picked for a summary, with what the claim replaced.
type dailySummaryClaim struct {
	userID   string
	timeZone string
	// at and date are what the claim wrote: the clock, and the local date.
	at   time.Time
	date time.Time
	// prevAt and prevDate are what they were before; the "changed" section starts at prevAt.
	prevAt   *time.Time
	prevDate *time.Time
}

// claimDailySummary picks one user who is due at now and marks their summary as claimed. It
// returns nil when nobody is due.
func (s *Server) claimDailySummary(ctx context.Context, now time.Time) (*dailySummaryClaim, error) {
	claim := dailySummaryClaim{at: now}
	err := s.db.QueryRow(ctx, dailySummaryClaimSQL, now).
		Scan(&claim.userID, &claim.timeZone, &claim.date, &claim.prevAt, &claim.prevDate)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &claim, nil
}

// releaseDailySummary gives a claim back after a mail that failed, so that the next tick tries
// again while the window is open, and makes the user wait until retryAt. It does nothing once
// something else changed the claim.
func (s *Server) releaseDailySummary(ctx context.Context, claim *dailySummaryClaim, retryAt time.Time) error {
	_, err := s.db.Exec(ctx,
		`UPDATE users SET daily_summary_last_at = $3, daily_summary_last_date = $4, daily_summary_retry_at = $5
		 WHERE id = $1 AND daily_summary_last_at = $2 AND daily_summary_last_date = $6`,
		claim.userID, claim.at, claim.prevAt, claim.prevDate, retryAt, claim.date)
	return err
}

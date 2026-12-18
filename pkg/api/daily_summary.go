package api

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

const (
	settingDailySummary = "daily_summary_enabled"

	dailySummaryInterval = time.Minute
	// dailySummariesPerRun bounds one run. Many people pick the same hour in the same zone, so more
	// can be due; the rest stay due and the next runs, a minute apart, take them, well inside the
	// window of 6 hours.
	dailySummariesPerRun = 200
	// A summary that failed is tried again after this long, while the window is open; after a
	// refusal of the address the wait is longer.
	dailySummaryRetryDelay = 5 * time.Minute
	// dailySummaryReleaseTimeout bounds giving a claim back once the jobs are stopping.
	dailySummaryReleaseTimeout = 5 * time.Second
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

// dailySummarizer runs the summaries. Its one goroutine claims and sends one user at a time, so a
// crash or a hung connection loses at most the summary in flight.
type dailySummarizer struct {
	s *Server
	// perRun is the most users one run serves, dailySummariesPerRun but for a test.
	perRun int
	// clock is the time of a run; the database's, so that servers whose clocks differ agree.
	clock func(ctx context.Context) (time.Time, error)
}

func newDailySummarizer(s *Server) *dailySummarizer {
	return &dailySummarizer{s: s, perRun: dailySummariesPerRun, clock: func(ctx context.Context) (now time.Time, err error) {
		err = s.db.QueryRow(ctx, `SELECT now()`).Scan(&now)
		return now, err
	}}
}

// runDailySummaries runs the summaries every minute until ctx ends.
func (s *Server) runDailySummaries(ctx context.Context) {
	summarizer := newDailySummarizer(s)
	ticker := time.NewTicker(dailySummaryInterval)
	defer ticker.Stop()
	for {
		err := summarizer.run(ctx)
		if ctx.Err() == nil {
			s.metrics.jobRan("daily summaries", resultOf(err))
			if err != nil {
				log.Error().Err(err).Msg("run daily summaries")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// run sends the summaries that are due. While the admin switch is off or mail is not set up (an unset
// public URL included, as no link could be built) nothing is claimed, so that the window can still
// catch up when mail comes back.
func (d *dailySummarizer) run(ctx context.Context) error {
	isOn, err := readSetting[bool](ctx, d.s, d.s.db, settingDailySummary)
	if err != nil || !isOn {
		return err
	}
	m, err := d.s.loadMailer(ctx)
	if err != nil || m == nil {
		return err
	}
	linkKey, err := d.s.mailLinkKey(ctx)
	if err != nil {
		return err
	}
	for range d.perRun {
		if ctx.Err() != nil {
			return nil
		}
		// The clock is read for every claim, so that a slow run does not shorten the wait of a
		// release, which counts from the time of its claim.
		now, err := d.clock(ctx)
		if err != nil {
			return err
		}
		claim, err := d.s.claimDailySummary(ctx, now)
		if err != nil || claim == nil {
			return err
		}
		d.send(ctx, m, linkKey, claim)
	}
	return nil
}

// send builds and mails the summary of a claim, and settles the claim by the outcome. Nothing
// to say, or a user who no longer wants it, leaves the claim standing: the day is used.
func (d *dailySummarizer) send(ctx context.Context, m *mailer, linkKey []byte, claim *dailySummaryClaim) {
	msg, err := d.s.dailySummaryMail(ctx, m, linkKey, claim)
	if errors.Is(err, errSummaryTooSlow) {
		// A retry would be as slow and keep the database busy again: this person gets none today.
		log.Warn().Str("user", claim.userID).Msg("a summary took too long to build, none is sent today")
		d.s.metrics.jobRan("daily summaries", "too slow")
		return
	}
	if errors.Is(err, errSummaryChoicesChanged) {
		// What was built is not what the person asks for now: the claim is given back for the next run,
		// which builds it as they chose. Not at once: the claim picks the same user first again, and
		// someone who keeps changing their settings would use up the run and starve the others.
		log.Info().Str("user", claim.userID).Msg("a summary was built before its settings changed, it is built in the next run")
		d.release(ctx, claim, dailySummaryInterval)
		return
	}
	if err != nil {
		log.Error().Err(err).Str("user", claim.userID).Msg("build a summary")
		d.release(ctx, claim, dailySummaryRetryDelay)
		return
	}
	if msg == nil {
		return
	}
	sendCtx, cancel := context.WithTimeout(ctx, mailSendTimeout)
	defer cancel()
	err = m.Send(sendCtx, *msg)
	var refusal *mail.RecipientRefusedError
	switch {
	case err == nil:
		d.markSent(ctx, claim.userID)
	case errors.As(err, &refusal):
		d.s.recordDelivery(context.WithoutCancel(ctx), claim.userID, channelSummary, outcomeFailed)
		log.Warn().Int("code", refusal.Err.Code).Str("user", claim.userID).Msg("the mail server refused the address of a summary")
		// Both give the same wait: the release writes it with the claim it gives back, and the count
		// writes it under the refusal rule, which sets the wait of the digests from the database's clock
		// when it is not told one. Telling it keeps the summary's wait on the clock of its claim.
		d.release(ctx, claim, mailRefusalRetryDelay)
		retryAt := claim.at.Add(mailRefusalRetryDelay)
		isGivenUp, err := d.s.countMailRefusal(context.WithoutCancel(ctx), claim.userID, summaryRetryColumn, &retryAt)
		if err != nil {
			log.Error().Err(err).Str("user", claim.userID).Msg("count a refusal of a summary")
		} else if isGivenUp {
			d.s.recordDelivery(context.WithoutCancel(ctx), claim.userID, channelSummary, outcomeDropped)
		}
	default:
		// A timeout after the DATA command is ambiguous: the server may have accepted the mail, and the
		// retry then sends a second one. Never retrying would lose summaries on every flaky connection.
		d.s.recordDelivery(context.WithoutCancel(ctx), claim.userID, channelSummary, outcomeFailed)
		log.Warn().Err(withoutReply(err)).Str("user", claim.userID).Msg("summary failed, will be tried again")
		d.release(ctx, claim, dailySummaryRetryDelay)
	}
}

// release gives a claim back and makes the user wait for delay. It also works while the jobs are
// stopping, which is when the mail in flight was aborted.
func (d *dailySummarizer) release(ctx context.Context, claim *dailySummaryClaim, delay time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dailySummaryReleaseTimeout)
	defer cancel()
	if err := d.s.releaseDailySummary(ctx, claim, claim.at.Add(delay)); err != nil {
		log.Error().Err(err).Str("user", claim.userID).Msg("release a summary")
	}
}

// markSent records a summary the mail server accepted: the refusals of the address are forgotten
// and the wait of an earlier failure is over. The mail is sent and cannot be taken back, so a
// failure here is only logged, and it is written even while the jobs are stopping.
func (d *dailySummarizer) markSent(ctx context.Context, userID string) {
	ctx = context.WithoutCancel(ctx)
	_, err := d.s.db.Exec(ctx,
		`UPDATE users SET notification_mail_refusals = 0, notification_mail_first_refusal_at = NULL, daily_summary_retry_at = NULL WHERE id = $1`, userID)
	if err != nil {
		log.Error().Err(err).Str("user", userID).Msg("mark a summary as sent")
	}
	d.s.recordDelivery(ctx, userID, channelSummary, outcomeSent)
}

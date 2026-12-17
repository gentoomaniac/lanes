package api

import (
	"context"
	"errors"
	"fmt"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

// The digests of the mail copies, see "Mail copies" in docs/design.md. A job runs every minute and
// mails the unread notifications of each user who is due, in one mail. It reads rows and never
// events, so a notification made while the listener was down is mailed all the same.

const (
	settingNotificationMail = "notification_mail_enabled"

	mailDigestInterval = time.Minute
	// mailDigestUsersPerRun bounds one run, so that a slow mail server cannot hold it for long.
	mailDigestUsersPerRun = 200
	// mailDigestRowsPerMail bounds the notifications one digest takes; the rest goes in the next.
	mailDigestRowsPerMail = 1000
	// mailDigestEntries is how many notifications the mail lists; the others are counted.
	mailDigestEntries = 20
	// mailDigestsPerUserPerDay caps the digests of one user, so that the shortest delay cannot
	// mean 288 mails a day.
	mailDigestsPerUserPerDay = 24
	// The copies are given up on when the server refused the address for good in at least this many
	// runs in a row and the first refusal is at least mailRefusalSpan old: a full mailbox, which
	// answers with a 5xx too, has a day to be emptied.
	mailRefusalsBeforeDropping = 3
	mailRefusalSpan            = 24 * time.Hour
	// A user whose mail failed is left alone for this long, so that a mail server that is down is
	// not asked about each of them every minute; after a refusal of the address the wait is longer.
	mailDigestRetryDelay  = 5 * time.Minute
	mailRefusalRetryDelay = time.Hour
)

// mailRecipientSQL says that user mu may get a digest now: copies on, an active person, the
// address confirmed, the last digest at least the delay ago, no failed mail waiting to be retried
// and below the cap of digests of the last 24 hours. It is part of the query that picks the users,
// so that those who cannot be mailed never use up its limit.
var mailRecipientSQL = `mu.mail_notifications AND NOT mu.deactivated AND NOT mu.is_bot
	  AND mu.notification_mail_confirmed_email = mu.email
	  AND (mu.notification_mail_last_at IS NULL OR mu.notification_mail_last_at <= now() - make_interval(mins => mu.mail_digest_minutes))
	  AND (mu.notification_mail_retry_at IS NULL OR mu.notification_mail_retry_at <= now())
	  AND (SELECT count(*) FROM notification_deliveries d
	       WHERE d.user_id = mu.id AND d.channel = 'mail' AND d.outcome = 'sent' AND d.created_at > now() - interval '24 hours') < ` + strconv.Itoa(mailDigestsPerUserPerDay)

// pendingMailSQL says that notification n (of activity a, for user mu) waits for a digest: unread,
// not handled, of a kind the user wants copies of, made after they turned the copies on and at
// most 7 days ago. Chat messages are not a kind of it (a mention in chat is a mention).
var pendingMailSQL = `n.mailed_at IS NULL AND n.read_at IS NULL
	  AND n.created_at > mu.notification_mail_since AND n.created_at > now() - interval '7 days'
	  AND CASE ` + notificationReasonSQL + `
	        WHEN ` + reasonMention.sql() + ` THEN mu.mail_mentions
	        WHEN ` + reasonAdded.sql() + ` THEN mu.mail_added
	        WHEN ` + reasonDue.sql() + ` THEN mu.mail_due_soon
	        WHEN ` + reasonWatching.sql() + ` THEN mu.mail_card_updates
	        ELSE false END`

// dueMailUsersSQL finds the users who may be due: those with a pending notification that is at
// least their delay old. Each is checked again before it is mailed.
var dueMailUsersSQL = `SELECT mu.id FROM users mu
	WHERE ` + mailRecipientSQL + `
	  AND EXISTS (SELECT 1 FROM notifications n JOIN activity a ON a.id = n.activity_id
	              WHERE n.user_id = mu.id AND ` + pendingMailSQL + `
	                AND n.created_at <= now() - make_interval(mins => mu.mail_digest_minutes))
	ORDER BY mu.notification_mail_last_at NULLS FIRST, mu.id
	LIMIT ` + strconv.Itoa(mailDigestUsersPerRun)

// mailDigester runs the digests. Its one goroutine is the only one that sends them, so two runs
// never overlap.
type mailDigester struct{ s *Server }

func newMailDigester(s *Server) *mailDigester { return &mailDigester{s: s} }

// runMailDigests runs the digests every minute until ctx ends.
func (s *Server) runMailDigests(ctx context.Context) {
	digester := newMailDigester(s)
	ticker := time.NewTicker(mailDigestInterval)
	defer ticker.Stop()
	for {
		err := digester.run(ctx)
		if ctx.Err() == nil {
			s.metrics.jobRan("mail digests", resultOf(err))
			if err != nil {
				log.Error().Err(err).Msg("run mail digests")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// mailer returns the mailer, or nil while nothing may be sent: mail is off or an admin turned the
// digests off. The notifications then stay pending until their 7 days are over.
func (d *mailDigester) mailer(ctx context.Context) (*mailer, error) {
	isOn, err := readSetting[bool](ctx, d.s, d.s.db, settingNotificationMail)
	if err != nil || !isOn {
		return nil, err
	}
	return d.s.loadMailer(ctx)
}

// run sends the digests that are due. The switches are read again before every mail, so that
// turning the digests off, or changing the mail settings, takes effect within the batch.
func (d *mailDigester) run(ctx context.Context) error {
	linkKey, err := d.s.mailLinkKey(ctx)
	if err != nil {
		return err
	}
	rows, err := d.s.db.Query(ctx, dueMailUsersSQL)
	if err != nil {
		return err
	}
	userIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, userID := range userIDs {
		if ctx.Err() != nil {
			return nil
		}
		m, err := d.mailer(ctx)
		if err != nil || m == nil {
			return err
		}
		if err := d.digest(ctx, m, linkKey, userID); err != nil {
			log.Error().Err(err).Str("user", userID).Msg("send a mail digest")
			d.retryLater(ctx, userID, mailDigestRetryDelay)
		}
	}
	return nil
}

// retryLater leaves the user out of the digests for delay.
func (d *mailDigester) retryLater(ctx context.Context, userID string, delay time.Duration) {
	_, err := d.s.db.Exec(ctx, `UPDATE users SET notification_mail_retry_at = now() + make_interval(secs => $2) WHERE id = $1`, userID, delay.Seconds())
	if err != nil {
		log.Error().Err(err).Str("user", userID).Msg("delay the mail digests of a user")
	}
}

// digest mails one user what is pending for them. Everything is read again here, at the moment of
// sending, so that nothing decided earlier (the due list, a failed attempt of the last run) can
// mail what the user switched off, read or lost access to since.
func (d *mailDigester) digest(ctx context.Context, m *mailer, linkKey []byte, userID string) error {
	var email, name string
	var delayMinutes int
	err := d.s.db.QueryRow(ctx,
		`SELECT mu.email, mu.name, mu.mail_digest_minutes FROM users mu WHERE mu.id = $1 AND `+mailRecipientSQL, userID).
		Scan(&email, &name, &delayMinutes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	pendingIDs, err := d.pendingIDs(ctx, userID)
	if err != nil || len(pendingIDs) == 0 {
		return err
	}
	readable, err := d.readableIDs(ctx, userID, pendingIDs, delayMinutes)
	if err != nil {
		return err
	}
	// What the user cannot read now is handled for good, even if they get access back.
	if _, err := d.s.db.Exec(ctx,
		`UPDATE notifications SET mailed_at = now() WHERE user_id = $1 AND id = ANY($2) AND NOT id = ANY($3) AND mailed_at IS NULL`,
		userID, pendingIDs, readable.ids); err != nil {
		return err
	}
	if len(readable.ids) == 0 || !readable.isOldestDue {
		return nil
	}

	shown := readable.ids[:min(len(readable.ids), mailDigestEntries)]
	entries, err := d.entries(ctx, m, userID, shown)
	if err != nil {
		return err
	}
	token, err := newUnsubscribeToken(linkKey, userID, email)
	if err != nil {
		return err
	}
	unsubscribeURL := m.link(unsubscribePath + "?token=" + url.QueryEscape(token))
	msg, err := templates.NotificationDigest(m.site(), name, entries, len(readable.ids)-len(entries),
		m.link("/"), m.link(unsubscribePagePath+"?token="+url.QueryEscape(token)))
	if err != nil {
		return err
	}
	msg.To = email
	msg.Headers = map[string]string{
		"List-Unsubscribe":      "<" + unsubscribeURL + ">",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		"Auto-Submitted":        "auto-generated",
		"Precedence":            "bulk",
	}

	sendCtx, cancel := context.WithTimeout(ctx, mailSendTimeout)
	defer cancel()
	err = m.Send(sendCtx, msg)
	var refusal *mail.RecipientRefusedError
	switch {
	case err == nil:
		return d.markSent(ctx, userID, readable.ids)
	case errors.As(err, &refusal):
		return d.countRefusal(ctx, userID, refusal)
	default:
		d.s.recordDelivery(ctx, userID, channelMail, outcomeFailed)
		log.Warn().Err(withoutReply(err)).Str("user", userID).Msg("mail digest failed, will be tried again")
		d.retryLater(ctx, userID, mailDigestRetryDelay)
		return nil
	}
}

// pendingIDs are the notifications of the user that wait for a digest, oldest first.
func (d *mailDigester) pendingIDs(ctx context.Context, userID string) ([]int64, error) {
	rows, err := d.s.db.Query(ctx,
		`SELECT n.id FROM users mu
		 JOIN notifications n ON n.user_id = mu.id JOIN activity a ON a.id = n.activity_id
		 WHERE mu.id = $1 AND `+pendingMailSQL+` ORDER BY n.id LIMIT `+strconv.Itoa(mailDigestRowsPerMail), userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// readableNotifications are those of the pending ones that the user can read now.
type readableNotifications struct {
	ids []int64
	// isOldestDue says that the oldest of them is at least as old as the user's delay.
	isOldestDue bool
}

func (d *mailDigester) readableIDs(ctx context.Context, userID string, ids []int64, delayMinutes int) (readableNotifications, error) {
	rows, err := d.s.db.Query(ctx,
		`SELECT n.id, n.created_at <= now() - make_interval(mins => $3)
		 FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND n.id = ANY($2) AND `+canReadSQL("n.user_id")+` ORDER BY n.id`,
		userID, ids, delayMinutes)
	if err != nil {
		return readableNotifications{}, err
	}
	defer rows.Close()
	readable := readableNotifications{ids: []int64{}} // not nil: a nil slice is NULL in a query
	for rows.Next() {
		var id int64
		var isDue bool
		if err := rows.Scan(&id, &isDue); err != nil {
			return readableNotifications{}, err
		}
		if len(readable.ids) == 0 {
			readable.isOldestDue = isDue
		}
		readable.ids = append(readable.ids, id)
	}
	return readable, rows.Err()
}

// entries loads the notifications the mail lists, with what the bell shows of them.
func (d *mailDigester) entries(ctx context.Context, m *mailer, userID string, ids []int64) ([]templates.DigestEntry, error) {
	rows, err := d.s.db.Query(ctx,
		notificationQuery+canReadSQL("n.user_id")+` AND n.id = ANY($2) ORDER BY n.id`, userID, ids)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, scanNotification)
	if err != nil {
		return nil, err
	}
	entries := make([]templates.DigestEntry, len(found))
	for i, n := range found {
		path := pathOfNotification(n)
		if path == "" {
			path = "/" // a chat has no page of its own
		}
		entries[i] = templates.DigestEntry{Group: groupOfNotification(n), Text: sentenceOfNotification(n), URL: m.link(path)}
	}
	return entries, nil
}

// sentenceOfNotification is what the bell says, as a sentence: "Anna commented on LT-1 Plan".
func sentenceOfNotification(n notification) string {
	action, subject, suffix := describeNotification(n)
	sentence := strings.Join(nonEmptyParts(action, subject, suffix), " ")
	if n.Actor != nil {
		sentence = n.Actor.Name + " " + sentence
	}
	return sentence
}

// groupOfNotification is the board or team a notification belongs to, which groups the mail.
func groupOfNotification(n notification) string {
	switch {
	case n.Board != nil:
		return n.Board.Title
	case n.Team != nil:
		return n.Team.Title
	default:
		return "Lanes"
	}
}

// markSent records a digest the mail server accepted: its notifications are handled and the
// next digest is a delay away. The mail is sent and cannot be taken back, so a failure here is
// returned to the log and the notifications go out again, rather than being lost.
func (d *mailDigester) markSent(ctx context.Context, userID string, ids []int64) error {
	err := d.s.inTxPlanned(ctx, txPlan{Users: rowLocks{userID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE notifications SET mailed_at = now() WHERE user_id = $1 AND id = ANY($2) AND mailed_at IS NULL`, userID, ids); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE users SET notification_mail_last_at = now(), notification_mail_refusals = 0,
			 notification_mail_first_refusal_at = NULL, notification_mail_retry_at = NULL WHERE id = $1`, userID)
		return err
	})
	if err != nil {
		return err
	}
	d.s.recordDelivery(ctx, userID, channelMail, outcomeSent)
	return nil
}

// countRefusal counts a run in which the mail server refused the address for good. After
// mailRefusalsBeforeDropping in a row, the first one at least mailRefusalSpan ago, the
// notifications are given up on and the copies are turned off, which the settings page tells the user.
func (d *mailDigester) countRefusal(ctx context.Context, userID string, refusal *mail.RecipientRefusedError) error {
	d.s.recordDelivery(ctx, userID, channelMail, outcomeFailed)
	log.Warn().Int("code", refusal.Err.Code).Str("user", userID).Msg("the mail server refused the address of a mail digest")
	isGivenUp := false
	err := d.s.inTxPlanned(ctx, txPlan{Users: rowLocks{userID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		var isEnough bool
		err := tx.QueryRow(ctx,
			`UPDATE users SET notification_mail_refusals = notification_mail_refusals + 1,
			        notification_mail_first_refusal_at = coalesce(notification_mail_first_refusal_at, now()),
			        notification_mail_retry_at = now() + make_interval(secs => $2)
			 WHERE id = $1
			 RETURNING notification_mail_refusals >= $3 AND notification_mail_first_refusal_at <= now() - make_interval(secs => $4)`,
			userID, mailRefusalRetryDelay.Seconds(), mailRefusalsBeforeDropping, mailRefusalSpan.Seconds()).Scan(&isEnough)
		if err != nil || !isEnough {
			return err
		}
		isGivenUp = true
		if _, err := tx.Exec(ctx, `UPDATE notifications SET mailed_at = now() WHERE user_id = $1 AND mailed_at IS NULL AND read_at IS NULL`, userID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE users SET mail_notifications = false, notification_mail_refusals = 0, notification_mail_first_refusal_at = NULL,
			 notification_mail_retry_at = NULL, notification_mail_refused_at = now() WHERE id = $1`, userID)
		return err
	})
	if isGivenUp && err == nil {
		d.s.recordDelivery(ctx, userID, channelMail, outcomeDropped)
	}
	return err
}

// withoutReply keeps the text of an SMTP server's reply out of the log: it may repeat the address.
func withoutReply(err error) error {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return fmt.Errorf("the mail server answered with code %d", reply.Code)
	}
	return err
}

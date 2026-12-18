package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

// Mail copies of notifications, see "Web Push and mail copies" in docs/design.md. This file holds
// the address confirmation and the user's switches; the digests are in mail_digests.go.

const (
	mailConfirmationTTL = 24 * time.Hour
	// mailConfirmationsPerUserPerDay is on top of mailsPerUserPerHour, so that the switch cannot
	// be used to mail an address over and over.
	mailConfirmationsPerUserPerDay = 3
	mailConfirmationWindow         = 24 * time.Hour
)

// mailConfirmedSQL is true while the address that a link confirmed is still the account's.
const mailConfirmedSQL = `coalesce(confirmed_email = email, false) AS mail_confirmed`

// mailRefusedSQL is true while the copies are off because the mail server refused the address.
const mailRefusedSQL = `(notification_mail_refused_at IS NOT NULL AND NOT mail_notifications) AS mail_refused`

// mailRetryColumn is the column of users in which a mail feature keeps its wait after a failed
// mail. The refusal counters are shared by the features, as they describe the address.
type mailRetryColumn string

const (
	digestRetryColumn  mailRetryColumn = "notification_mail_retry_at"
	summaryRetryColumn mailRetryColumn = "daily_summary_retry_at"
)

// mailDigestMinuteChoices are the delays a user may pick between a notification and its mail.
var mailDigestMinuteChoices = []int{5, 10, 30, 60}

var (
	errInvalidMailConfirmation  = badRequest("this confirmation link is invalid or has expired")
	errTooManyMailConfirmations = newError(http.StatusTooManyRequests, "too many confirmation mails today, try again tomorrow")
	// errMailAddressUnconfirmed makes the PATCH that turns copies on send the confirmation instead.
	errMailAddressUnconfirmed = errors.New("the address for mail copies is not confirmed")
)

// confirmationPurpose is what an address confirmation is for: the wording of the mail and the
// page the link leads to. The name is the "for" of the send route and of the link; the page turns
// on the matching switch afterwards, except for two-step verification, which has none.
type confirmationPurpose struct {
	name string
	page string
	mail templates.ConfirmationPurpose
}

var (
	confirmForCopies    = confirmationPurpose{"mail-copies", "/settings/preferences", templates.ConfirmForCopies}
	confirmForSummary   = confirmationPurpose{"summary", "/settings/preferences", templates.ConfirmForSummary}
	confirmForTwoFactor = confirmationPurpose{"two-factor", "/settings/security", templates.ConfirmForTwoFactor}
)

var confirmationPurposes = []confirmationPurpose{confirmForCopies, confirmForSummary, confirmForTwoFactor}

func (s *Server) registerNotificationMailRoutes() {
	s.routeAuthed("POST /api/me/email/confirmation", s.sendEmailConfirmation)
	s.routeAuthed("POST /api/me/email/confirm", s.confirmEmail)
	// The old path stays for one release: open tabs and links in flight still use it.
	s.routeAuthed("POST /api/me/notification-mail/confirm", s.confirmEmail)
}

// validateMail checks the mail fields of a notification settings patch. Copies can be turned off
// with a token, but everything else about them is the login session's: a receiver for the
// account's notifications must not be planted with a stolen token.
func (p patchNotificationSettingsRequest) validateMail(auth authResult) error {
	isOnlyTurningOff := p.MailNotifications != nil && !*p.MailNotifications &&
		p.MailMentions == nil && p.MailAdded == nil && p.MailDueSoon == nil && p.MailCardUpdates == nil && p.MailDigestMinutes == nil
	hasMailField := p.MailNotifications != nil || p.MailMentions != nil || p.MailAdded != nil ||
		p.MailDueSoon != nil || p.MailCardUpdates != nil || p.MailDigestMinutes != nil
	if auth.usesToken() && hasMailField && !isOnlyTurningOff {
		return errTokenNotAllowed
	}
	if p.MailDigestMinutes != nil && !slices.Contains(mailDigestMinuteChoices, *p.MailDigestMinutes) {
		return badRequest("mail_digest_minutes must be 5, 10, 30 or 60")
	}
	return nil
}

// mailTurnedOnAssignments are the assignments that go with a patch turning copies or the summary
// on. For the copies the time is noted, so that what happened while they were off is never
// mailed; for both, the refusals of the mail server are forgotten (they describe the address),
// and the summary starts without a wait. copiesParam and summaryParam are the placeholders of
// mail_notifications and daily_summary.
func mailTurnedOnAssignments(copiesParam, summaryParam int) []string {
	copiesTurnedOn := fmt.Sprintf(`(coalesce($%d, mail_notifications) AND NOT mail_notifications)`, copiesParam)
	summaryTurnedOn := fmt.Sprintf(`(coalesce($%d, daily_summary) AND NOT daily_summary)`, summaryParam)
	either := copiesTurnedOn + ` OR ` + summaryTurnedOn
	return []string{
		`notification_mail_since = CASE WHEN ` + copiesTurnedOn + ` THEN now() ELSE notification_mail_since END`,
		`notification_mail_refused_at = CASE WHEN ` + either + ` THEN NULL ELSE notification_mail_refused_at END`,
		`notification_mail_refusals = CASE WHEN ` + either + ` THEN 0 ELSE notification_mail_refusals END`,
		`notification_mail_first_refusal_at = CASE WHEN ` + either + ` THEN NULL ELSE notification_mail_first_refusal_at END`,
		`daily_summary_retry_at = CASE WHEN ` + summaryTurnedOn + ` THEN NULL ELSE daily_summary_retry_at END`,
	}
}

// mailCopiesAreAvailable tells whether the server can send mail copies: mail is set up and the
// admin has not turned the digests off.
func (s *Server) mailCopiesAreAvailable(ctx context.Context) (bool, error) {
	return s.mailFeatureIsAvailable(ctx, settingNotificationMail)
}

// mailFeatureIsAvailable tells whether mail is set up and the admin switch of a mail feature is on.
func (s *Server) mailFeatureIsAvailable(ctx context.Context, adminSwitch string) (bool, error) {
	isOn, err := readSetting[bool](ctx, s, s.db, adminSwitch)
	if err != nil || !isOn {
		return false, err
	}
	settings, err := s.loadMailSettings(ctx, s.db)
	return settings.isEnabled(), err
}

// requireConfirmedMailAddress fails with errMailAddressUnconfirmed unless the address of the user
// was confirmed. The caller has the user row locked.
func requireConfirmedMailAddress(ctx context.Context, tx pgx.Tx, userID string) error {
	var isConfirmed bool
	err := tx.QueryRow(ctx, `SELECT `+mailConfirmedSQL+` FROM users WHERE id = $1`, userID).Scan(&isConfirmed)
	if err != nil {
		return err
	}
	if !isConfirmed {
		return errMailAddressUnconfirmed
	}
	return nil
}

// answerWithMailConfirmation mails the confirmation link and answers the PATCH that asked for a
// mail feature with 409 and confirmation_sent, as the feature was not turned on.
func (s *Server) answerWithMailConfirmation(w http.ResponseWriter, r *http.Request, m *mailer, userID string, purpose confirmationPurpose) error {
	if err := s.sendMailConfirmation(r.Context(), m, userID, purpose); err != nil {
		return err
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":             "confirm your address first: a link was mailed to it",
		"confirmation_sent": true,
	})
	return nil
}

// sendMailConfirmation stores a new token for the address of the account, replacing the old one,
// and mails the link to that address, never to one from the request. The link says its purpose
// in "for": the token confirms an address and nothing else, and the page only needs to know
// which switch to turn on afterwards.
func (s *Server) sendMailConfirmation(ctx context.Context, m *mailer, userID string, purpose confirmationPurpose) error {
	if !s.mailConfirmations.allow(userID, 1) {
		return errTooManyMailConfirmations
	}
	if !s.mailLimit.allow(userID, 1) {
		return errTooManyMails
	}
	var email, name, token string
	err := s.inTxPlanned(ctx, txPlan{Users: rowLocks{userID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1 AND NOT deactivated AND NOT is_bot`, userID).Scan(&email, &name); err != nil {
			return err
		}
		var err error
		if token, err = newToken(); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO email_confirmations (user_id, token_hash, email, expires_at)
			 VALUES ($1, $2, $3, now() + make_interval(secs => $4))
			 ON CONFLICT (user_id) DO UPDATE SET token_hash = $2, email = $3, expires_at = excluded.expires_at`,
			userID, hashToken(token), email, mailConfirmationTTL.Seconds())
		return err
	})
	if err != nil {
		return err
	}
	link := purpose.page + "?confirm-mail=" + url.QueryEscape(token) + "&for=" + purpose.name
	msg, err := templates.EmailConfirmation(m.site(), name, m.link(link), purpose.mail)
	if err != nil {
		return err
	}
	msg.To = email
	if err := m.Send(ctx, msg); err != nil {
		log.Warn().Err(err).Str("user", userID).Msg("mail address confirmation failed")
		return newError(http.StatusBadGateway, "could not send the confirmation mail")
	}
	return nil
}

type sendEmailConfirmationRequest struct {
	For string `json:"for"`
}

// sendEmailConfirmation mails the confirmation link for the purpose in "for" (mail copies when it
// is absent). It is the button of the pages that need a confirmed address, with mail off it is a
// 409, and it shares the 3 a day of the PATCHes that send the same mail.
func (s *Server) sendEmailConfirmation(w http.ResponseWriter, r *http.Request, me *user) error {
	var body sendEmailConfirmationRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.For == "" {
		body.For = confirmForCopies.name
	}
	i := slices.IndexFunc(confirmationPurposes, func(p confirmationPurpose) bool { return p.name == body.For })
	if i < 0 {
		return badRequest(`"for" must be mail-copies, summary or two-factor`)
	}
	m, err := s.loadMailer(r.Context())
	if err != nil {
		return err
	}
	if m == nil {
		return newError(http.StatusConflict, errMailOff.message)
	}
	if err := s.sendMailConfirmation(r.Context(), m, me.ID, confirmationPurposes[i]); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type confirmEmailRequest struct {
	Token string `json:"token"`
}

// confirmEmail uses the token of the mail. It works once, only for the user it was
// made for and only while the account still has the address it was sent to. It confirms the
// address and does not turn copies on: the page does that next, as the person asked.
func (s *Server) confirmEmail(w http.ResponseWriter, r *http.Request, me *user) error {
	var body confirmEmailRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if !isTokenShaped(body.Token) {
		return errInvalidMailConfirmation
	}
	err := s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		var email string
		err := tx.QueryRow(r.Context(),
			`DELETE FROM email_confirmations
			 WHERE user_id = $1 AND token_hash = $2 AND expires_at > now() RETURNING email`,
			me.ID, hashToken(body.Token)).Scan(&email)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalidMailConfirmation
		}
		if err != nil {
			return err
		}
		done, err := tx.Exec(r.Context(),
			`UPDATE users SET confirmed_email = $2 WHERE id = $1 AND email = $2 AND NOT deactivated`,
			me.ID, email)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return errInvalidMailConfirmation
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// countMailRefusal counts a mail the server refused for good and makes the feature wait in
// retryColumn until retryAt, an hour from now (by the database's clock) when that is nil.
// After mailRefusalsBeforeDropping in a row, the first at least mailRefusalSpan ago, the address
// is given up on: what is pending is handled and both mail features are turned off, which the
// settings page tells the user. One address serves both, so a refusal of one counts against the
// other too. It returns whether the address was given up on.
func (s *Server) countMailRefusal(ctx context.Context, userID string, retryColumn mailRetryColumn, retryAt *time.Time) (bool, error) {
	isGivenUp := false
	err := s.inTxPlanned(ctx, txPlan{Users: rowLocks{userID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		var isEnough bool
		err := tx.QueryRow(ctx,
			`UPDATE users SET notification_mail_refusals = notification_mail_refusals + 1,
			        notification_mail_first_refusal_at = coalesce(notification_mail_first_refusal_at, now()),
			        `+string(retryColumn)+` = coalesce($5::timestamptz, now() + make_interval(secs => $2))
			 WHERE id = $1
			 RETURNING notification_mail_refusals >= $3 AND notification_mail_first_refusal_at <= now() - make_interval(secs => $4)`,
			userID, mailRefusalRetryDelay.Seconds(), mailRefusalsBeforeDropping, mailRefusalSpan.Seconds(), retryAt).Scan(&isEnough)
		if err != nil || !isEnough {
			return err
		}
		isGivenUp = true
		if _, err := tx.Exec(ctx, `UPDATE notifications SET mailed_at = now() WHERE user_id = $1 AND mailed_at IS NULL AND read_at IS NULL`, userID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE users SET mail_notifications = false, daily_summary = false, notification_mail_refusals = 0,
			 notification_mail_first_refusal_at = NULL, notification_mail_retry_at = NULL, daily_summary_retry_at = NULL,
			 notification_mail_refused_at = now() WHERE id = $1`, userID)
		return err
	})
	return isGivenUp, err
}

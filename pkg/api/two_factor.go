package api

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail/templates"
	"github.com/gentoomaniac/lanes/pkg/totp"
)

// Turning two-step verification on and off, see "Two-step verification" in docs/design.md. The
// second login step itself is in two_factor_login.go.

const (
	recoveryCodeCount = 10
	// recoveryCodeBytes are 80 random bits, 16 base32 characters.
	recoveryCodeBytes = 10
	// pendingEnrolmentLifetime is how long a setup that was never confirmed with a code is kept.
	pendingEnrolmentLifetime = time.Hour
	// twoFactorMailsPerUserPerHour limits the mails about the second step, never the action.
	twoFactorMailsPerUserPerHour = 3
	twoFactorIssuer              = "Lanes"
)

var (
	errTwoFactorIsOn  = &apiError{status: http.StatusConflict, message: "two-step verification is already on", code: "two_factor_on"}
	errTwoFactorIsOff = &apiError{status: http.StatusConflict, message: "two-step verification is not on", code: "two_factor_off"}
	errNoEnrolment    = &apiError{status: http.StatusConflict, message: "start the setup first", code: "no_setup"}
	// errEmailUnconfirmed keeps someone who registered another person's address from turning the
	// second step on and so keeping it when the owner resets the password by mail.
	errEmailUnconfirmed = &apiError{status: http.StatusConflict, message: "confirm your email address first", code: "email_unconfirmed"}
	errBotTwoFactor     = newError(http.StatusConflict, "bots have no two-step verification")
	errCodeNotSixDigits = badRequest("enter the 6-digit code of your authenticator app")
	// errFactorSessionRequired is for a password session that did not pass the second step.
	errFactorSessionRequired = &apiError{status: http.StatusForbidden, message: "log in again with your second step to do this", code: "two_factor_required"}
	// errCurrentCodeRequired is for an action that needs a current code when the account has
	// two-step on and the request has none; the page asks for one and sends the request again.
	errCurrentCodeRequired = &apiError{status: http.StatusForbidden, message: "enter a code from your authenticator app to do this", code: "code_required"}
)

func (s *Server) registerTwoFactorRoutes() {
	s.routeAuthed("GET /api/me/two-factor", s.twoFactorStatus)
	s.routeAuthed("POST /api/me/two-factor/setup", s.setupTwoFactor)
	s.routeAuthed("POST /api/me/two-factor/enable", s.enableTwoFactor)
	s.routeAuthed("POST /api/me/two-factor/disable", s.disableTwoFactor)
	s.routeAuthed("POST /api/me/two-factor/recovery-codes", s.regenerateRecoveryCodes)
}

type twoFactorStatusAnswer struct {
	Enabled           bool       `json:"enabled"`
	EnabledAt         *time.Time `json:"enabled_at"`
	RecoveryCodesLeft int        `json:"recovery_codes_left"`
	HasPassword       bool       `json:"has_password" doc:"False for an account that signs in only through a provider: two-step verification then only guards a password added later."`
}

type twoFactorSetupAnswer struct {
	Secret     string `json:"secret" doc:"The shared secret in base32, in groups of four, to type into an authenticator app that cannot scan."`
	OtpauthURI string `json:"otpauth_uri" doc:"The otpauth:// address an authenticator app reads from a QR code."`
}

type twoFactorCodeRequest struct {
	// Code is a code of the authenticator app; the actions that weaken the second step also take a recovery code.
	Code string `json:"code"`
}

type recoveryCodesAnswer struct {
	RecoveryCodes []string `json:"recovery_codes" doc:"Ten single-use codes, shown only in this answer."`
}

func (s *Server) twoFactorStatus(w http.ResponseWriter, r *http.Request, me *user) error {
	answer := twoFactorStatusAnswer{}
	err := s.db.QueryRow(r.Context(),
		`SELECT `+hasPasswordSQL+`, f.enabled_at,
		        (SELECT count(*) FROM two_factor_recovery_codes c WHERE c.user_id = u.id AND c.used_at IS NULL)
		 FROM users u LEFT JOIN user_two_factor f ON f.user_id = u.id AND f.enabled_at IS NOT NULL
		 WHERE u.id = $1`, me.ID).Scan(&answer.HasPassword, &answer.EnabledAt, &answer.RecoveryCodesLeft)
	if err != nil {
		return err
	}
	answer.Enabled = answer.EnabledAt != nil
	if !answer.Enabled {
		// What is left of an earlier set is no use without the factor.
		answer.RecoveryCodesLeft = 0
	}
	writeNoStoreJSON(w, answer)
	return nil
}

// writeNoStoreJSON answers with a body that must not stay in any cache: it holds a secret or the
// state of the second step.
func writeNoStoreJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, body)
}

// setupTwoFactor makes the pending secret of an enrolment, replacing an earlier one. It turns
// nothing on: that needs a code of the secret (enableTwoFactor).
func (s *Server) setupTwoFactor(w http.ResponseWriter, r *http.Request, me *user) error {
	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return err
	}
	issuer, err := s.twoFactorIssuerName(r.Context())
	if err != nil {
		return err
	}
	mailer, err := s.loadMailer(r.Context())
	if err != nil {
		return err
	}
	secret, err := totp.NewSecret()
	if err != nil {
		return err
	}
	sealed, err := sealTwoFactorSecret(aead, me.ID, secret)
	if err != nil {
		return err
	}
	var email string
	err = s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var isBot, isConfirmed bool
		err := tx.QueryRow(r.Context(), `SELECT email, is_bot, coalesce(confirmed_email = email, false) FROM users WHERE id = $1`, me.ID).
			Scan(&email, &isBot, &isConfirmed)
		if err != nil {
			return err
		}
		if isBot {
			return errBotTwoFactor
		}
		isOn, err := twoFactorIsOn(r.Context(), tx, me.ID)
		if err != nil {
			return err
		}
		if isOn {
			return errTwoFactorIsOn
		}
		// Without mail nobody can be asked, so the corner stays and an admin is the way out.
		if mailer != nil && !isConfirmed {
			return errEmailUnconfirmed
		}
		_, err = tx.Exec(r.Context(),
			`INSERT INTO user_two_factor (user_id, secret) VALUES ($1, $2)
			 ON CONFLICT (user_id) DO UPDATE SET secret = $2, last_used_step = 0, created_at = now()`, me.ID, sealed)
		return err
	})
	if err != nil {
		return err
	}
	writeNoStoreJSON(w, twoFactorSetupAnswer{Secret: totp.EncodeSecret(secret), OtpauthURI: totp.URI(issuer, email, secret)})
	return nil
}

// twoFactorIssuerName is what the authenticator app shows beside the account: "Lanes" plus the
// host of the public address in brackets when it is set, so that two instances are told apart.
func (s *Server) twoFactorIssuerName(ctx context.Context) (string, error) {
	publicURL, err := getSetting(ctx, s.db, settingPublicURL, s.cfg.PublicURL)
	if err != nil {
		return "", err
	}
	if parsed, err := url.Parse(publicURL); err == nil && parsed.Host != "" {
		return twoFactorIssuer + " (" + parsed.Host + ")", nil
	}
	return twoFactorIssuer, nil
}

// enableTwoFactor turns two-step on with the first valid code of the pending secret. The
// account's other sessions end (they have not passed a second step), and the current one gets a
// new secret with no grace, so that a copy of the cookie from before the enrolment stops working
// at once, and the stamp of the second step.
func (s *Server) enableTwoFactor(w http.ResponseWriter, r *http.Request, me *user) error {
	var body twoFactorCodeRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	code, err := normalizeCode(body.Code)
	if err != nil {
		return err
	}
	if !isTOTPCode(code) {
		return errCodeNotSixDigits
	}
	cookieValue, ok := sessionSecretOf(r)
	if !ok {
		return errUnauthorized
	}
	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return err
	}
	shown, hashes, err := newRecoveryCodes()
	if err != nil {
		return err
	}
	var newSecret string
	var expires time.Time
	err = s.countingWrongCodes(r, me.ID, "enable", func() error {
		return s.inTxPlanned(withSessionWrite(r.Context()), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
			var sealed []byte
			var lastUsedStep int64
			var isOn bool
			err := tx.QueryRow(r.Context(),
				`SELECT secret, last_used_step, enabled_at IS NOT NULL FROM user_two_factor WHERE user_id = $1 FOR UPDATE`, me.ID).
				Scan(&sealed, &lastUsedStep, &isOn)
			if errors.Is(err, pgx.ErrNoRows) {
				return errNoEnrolment
			}
			if err != nil {
				return err
			}
			if isOn {
				return errTwoFactorIsOn
			}
			_, refusal, err := s.checkCode(r.Context(), tx, secondStepRequest{userID: me.ID, code: code, aead: aead}, sealed, lastUsedStep)
			if err != nil {
				return err
			}
			if refusal != nil {
				return refusal
			}
			if _, err := tx.Exec(r.Context(), `UPDATE user_two_factor SET enabled_at = now() WHERE user_id = $1`, me.ID); err != nil {
				return err
			}
			if err := replaceRecoveryCodes(r.Context(), tx, me.ID, hashes); err != nil {
				return err
			}
			if _, err := endOtherSessions(r.Context(), tx, me.ID, cookieValue); err != nil {
				return err
			}
			if newSecret, expires, err = replaceSessionSecretAndStamp(r.Context(), tx, me.ID, cookieValue); err != nil {
				return err
			}
			return recordAudit(r.Context(), tx, auditEntry{Kind: auditTwoFactorEnabled, TargetType: auditTargetUser, TargetID: me.ID})
		})
	})
	if err != nil {
		return err
	}
	s.mailTwoFactorNotice(me.ID, templates.TwoFactorNotice{Event: templates.TwoFactorTurnedOn})
	s.setSessionCookie(w, newSecret, expires)
	writeNoStoreJSON(w, recoveryCodesAnswer{RecoveryCodes: shown})
	return nil
}

// disableTwoFactor turns two-step off. A stolen session plus a phished password must not be able
// to switch the protection off, so it needs sudo, a session that passed the second step and a
// current code.
func (s *Server) disableTwoFactor(w http.ResponseWriter, r *http.Request, me *user) error {
	err := s.changeWithCode(r, me, "disable", func(tx pgx.Tx) error {
		// The challenges first, then the factor rows: the lock order of the login.
		if err := deleteLoginChallenges(r.Context(), tx, me.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM two_factor_recovery_codes WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM user_two_factor WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{Kind: auditTwoFactorDisabled, TargetType: auditTargetUser, TargetID: me.ID})
	})
	if err != nil {
		return err
	}
	s.mailTwoFactorNotice(me.ID, templates.TwoFactorNotice{Event: templates.TwoFactorTurnedOff})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// regenerateRecoveryCodes replaces the set of recovery codes, on the terms of disableTwoFactor.
func (s *Server) regenerateRecoveryCodes(w http.ResponseWriter, r *http.Request, me *user) error {
	shown, hashes, err := newRecoveryCodes()
	if err != nil {
		return err
	}
	err = s.changeWithCode(r, me, "recovery_codes", func(tx pgx.Tx) error {
		if err := replaceRecoveryCodes(r.Context(), tx, me.ID, hashes); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{Kind: auditTwoFactorCodesRegenerated, TargetType: auditTargetUser, TargetID: me.ID})
	})
	if err != nil {
		return err
	}
	s.mailTwoFactorNotice(me.ID, templates.TwoFactorNotice{Event: templates.TwoFactorNewRecoveryCodes})
	writeNoStoreJSON(w, recoveryCodesAnswer{RecoveryCodes: shown})
	return nil
}

// changeWithCode runs change in the transaction of an action that weakens or renews the second
// step: sudo first, then a session that passed the second step, then a current code (an app code
// or a recovery code), all under the user's lock so that a window that ends or a deactivation
// that races the request wins. Wrong codes count against the limits of the second login step.
func (s *Server) changeWithCode(r *http.Request, me *user, action string, change func(tx pgx.Tx) error) error {
	var body twoFactorCodeRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	code, err := normalizeCode(body.Code)
	if err != nil {
		return err
	}
	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return err
	}
	return s.countingWrongCodes(r, me.ID, action, func() error {
		return s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
			if err := requireFactorSessionTx(r, tx, me); err != nil {
				return err
			}
			if _, err := s.checkFactorCode(r.Context(), tx, me.ID, code, aead); err != nil {
				return err
			}
			return change(tx)
		})
	})
}

// checkFactorCode checks a code against an account that has two-step on and spends it. It
// returns the kind of code that was right ("totp" or "recovery"); a wrong or used code is the
// error. The caller holds the user's lock.
func (s *Server) checkFactorCode(ctx context.Context, tx pgx.Tx, userID, code string, aead cipher.AEAD) (string, error) {
	var sealed []byte
	var lastUsedStep int64
	err := tx.QueryRow(ctx, `SELECT secret, last_used_step FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL FOR UPDATE`, userID).
		Scan(&sealed, &lastUsedStep)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errTwoFactorIsOff
	}
	if err != nil {
		return "", err
	}
	kind, refusal, err := s.checkCode(ctx, tx, secondStepRequest{userID: userID, code: code, aead: aead}, sealed, lastUsedStep)
	if err != nil {
		return "", err
	}
	if refusal != nil {
		return "", refusal
	}
	return kind, nil
}

// requireFreshFactorTx is what the routes ask on top of sudo that could give the acting admin
// another local-admin identity (see "Every way to another local-admin identity needs a fresh
// factor" in docs/design.md). While the admin has two-step on it is requireFactorSessionTx plus a
// current code, which is spent; an admin without two-step is not asked. It says whether a code
// was checked. The caller counts the code with a codeGuess around the transaction.
func (s *Server) requireFreshFactorTx(r *http.Request, tx pgx.Tx, me *user, typedCode string, aead cipher.AEAD) (isChecked bool, err error) {
	isOn, err := twoFactorIsOn(r.Context(), tx, me.ID)
	if err != nil || !isOn {
		return false, err
	}
	if err := requireFactorSessionTx(r, tx, me); err != nil {
		return false, err
	}
	if typedCode == "" {
		return false, errCurrentCodeRequired
	}
	code, err := normalizeCode(typedCode)
	if err != nil {
		return false, err
	}
	if _, err := s.checkFactorCode(r.Context(), tx, me.ID, code, aead); err != nil {
		return false, err
	}
	return true, nil
}

// requireFactorSessionTx fails with two_factor_required when the account has two-step on and the
// session of the request is a password session that did not pass the second step: a session from
// before the enrolment, which a stolen cookie could be. A session made by a provider login counts
// as having passed, as the login itself never asks it for a code. It runs after requireSudoTx,
// under the user's lock.
func requireFactorSessionTx(r *http.Request, tx pgx.Tx, me *user) error {
	isOn, err := twoFactorIsOn(r.Context(), tx, me.ID)
	if err != nil || !isOn {
		return err
	}
	secret, ok := sessionSecretOf(r)
	if !ok {
		return errUnauthorized
	}
	var isSatisfied bool
	err = tx.QueryRow(r.Context(),
		`SELECT second_factor_at IS NOT NULL OR auth_method <> $3 FROM sessions
		 WHERE `+secretMatches("$1")+` AND user_id = $2 AND expires_at > now()`,
		hashToken(secret), me.ID, authMethodPassword).Scan(&isSatisfied)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	if !isSatisfied {
		return errFactorSessionRequired
	}
	return nil
}

// newRecoveryCodes makes a set: the codes as the person sees them (xxxx-xxxx-xxxx-xxxx) and the
// hashes of their normalised form, which is all that is stored.
func newRecoveryCodes() (shown []string, hashes [][]byte, err error) {
	for range recoveryCodeCount {
		raw := make([]byte, recoveryCodeBytes)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		code := base32.StdEncoding.EncodeToString(raw)
		shown = append(shown, code[:4]+"-"+code[4:8]+"-"+code[8:12]+"-"+code[12:])
		hashes = append(hashes, hashToken(code))
	}
	return shown, hashes, nil
}

// replaceRecoveryCodes stores a new set and deletes the old one, used codes included.
func replaceRecoveryCodes(ctx context.Context, tx pgx.Tx, userID string, hashes [][]byte) error {
	if _, err := tx.Exec(ctx, `DELETE FROM two_factor_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO two_factor_recovery_codes (user_id, code_hash) SELECT $1, unnest($2::bytea[])`, userID, hashes)
	return err
}

// replaceSessionSecretAndStamp gives the session of the cookie a new secret and the stamp of the
// second step. Unlike the secret that sudo mode rotates, the old one gets no grace: enrolling is
// a change of credentials, and a copy of the old cookie must not outlive it. The streams the
// session has open end, and the browser reconnects with the new cookie.
func replaceSessionSecretAndStamp(ctx context.Context, tx pgx.Tx, userID, cookieValue string) (newSecret string, expires time.Time, err error) {
	if newSecret, err = newToken(); err != nil {
		return "", time.Time{}, err
	}
	var sessionID string
	err = tx.QueryRow(ctx,
		`UPDATE sessions SET token_hash = $3, prev_secret_hash = NULL, prev_valid_until = NULL, second_factor_at = now()
		 WHERE token_hash = $1 AND user_id = $2 AND expires_at > now() RETURNING id, expires_at`,
		hashToken(cookieValue), userID, hashToken(newSecret)).Scan(&sessionID, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, errUnauthorized
	}
	if err != nil {
		return "", time.Time{}, err
	}
	return newSecret, expires, notifyUser(ctx, tx, userEvent{Type: eventSessionEnded, UserID: userID, SessionID: sessionID})
}

// codeGuess is the claim of a request on the limits of wrong codes while its transaction may check
// a code of the account in a session. Started before the transaction, finished with its result: a
// wrong or used code stays counted against the same limits as the second login step (the client
// address, the account for the window and the day); a right code, a request refused for another
// reason and a server failure give the attempt back.
type codeGuess struct {
	s              *Server
	r              *http.Request
	userID, action string
	attempt        codeAttempt
	isReserved     bool
}

// startCodeGuess reserves the limits. A request that has no code (isCodeGiven false) guesses
// nothing, and reserves nothing.
func (s *Server) startCodeGuess(r *http.Request, userID, action string, isCodeGiven bool) (codeGuess, error) {
	guess := codeGuess{s: s, r: r, userID: userID, action: action}
	if !isCodeGiven {
		return guess, nil
	}
	var err error
	guess.attempt, err = s.reserveCodeAttempt(r, userID)
	guess.isReserved = err == nil
	return guess, err
}

// finish settles the reservation with the result of the request and returns it.
func (g codeGuess) finish(err error) error {
	if !g.isReserved {
		return err
	}
	if errors.Is(err, errWrongCode) || errors.Is(err, errCodeUsed) {
		reason := "wrong_code"
		if errors.Is(err, errCodeUsed) {
			reason = "code_used"
		}
		g.s.metrics.twoFactorRefused(reason)
		g.s.auditTwoFactorRefusal(g.r.Context(), auditEntry{
			Kind: auditTwoFactorFailed, TargetType: auditTargetUser, TargetID: g.userID,
			Details: map[string]any{"reason": reason, "action": g.action},
		}, "")
		return err
	}
	g.s.refundCodeAttempt(g.attempt)
	return err
}

// countingWrongCodes runs a check of a code that is always given, within its codeGuess.
func (s *Server) countingWrongCodes(r *http.Request, userID, action string, check func() error) error {
	guess, err := s.startCodeGuess(r, userID, action, true)
	if err != nil {
		return err
	}
	return guess.finish(check())
}

// reserveCodeAttempt counts the request against the limits of wrong codes before the check, so
// that parallel guesses cannot slip under them.
func (s *Server) reserveCodeAttempt(r *http.Request, userID string) (codeAttempt, error) {
	ip := s.clientIP(r)
	attempt, err := s.reserveCodeAddress(ip)
	if err != nil {
		s.metrics.twoFactorRefused("throttled")
		s.auditTwoFactorThrottled(r.Context(), limitRefusal{limit: "address", key: addressBucket(ip)}, "")
		return codeAttempt{}, err
	}
	if limit, err := s.reserveCodeAccount(&attempt, userID); err != nil {
		s.metrics.twoFactorRefused("throttled")
		s.auditTwoFactorThrottled(r.Context(), limitRefusal{limit: limit, key: userID}, userID)
		return codeAttempt{}, err
	}
	return attempt, nil
}

// mailTwoFactorNotice tells the owner of the account what happened to its second step, best
// effort and only while mail is on. The mails are limited per user and hour; the action never is.
func (s *Server) mailTwoFactorNotice(userID string, notice templates.TwoFactorNotice) {
	notice.When = s.now()
	s.workers.start("two-step mail", func() {
		ctx, cancel := context.WithTimeout(s.ctx, mailSendTimeout)
		defer cancel()
		m, err := s.loadMailer(ctx)
		if err != nil {
			log.Error().Err(err).Msg("load the mail settings for the two-step mail")
			return
		}
		if m == nil {
			return
		}
		var email, name string
		err = s.db.QueryRow(ctx, `SELECT email, name FROM users WHERE id = $1 AND NOT deactivated AND NOT is_bot`, userID).Scan(&email, &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return
		}
		if err != nil {
			log.Error().Err(err).Str("user", userID).Msg("read the address for the two-step mail")
			return
		}
		// The slot is taken only for a mail that is sent: with mail off nothing counts.
		if !s.twoFactorMails.allow(userID, 1) {
			return
		}
		msg, err := templates.TwoFactor(m.site(), name, notice, m.link("/settings/security"))
		if err == nil {
			msg.To = email
			err = m.Send(ctx, msg)
		}
		if err != nil {
			log.Warn().Err(err).Str("user", userID).Msg("two-step mail failed")
		}
	})
}

// resetTwoFactor is the break-glass of a person who lost their authenticator and recovery codes:
// an admin turns two-step off for them. It needs a local admin (a group-given right can vanish at
// the provider's move, and the break-glass must not rest on it) and sudo, is audited and mailed,
// and leaves sessions and tokens alone: nothing is known to be stolen, the breach buttons exist
// for that. An admin turns off their own with the normal route, which asks for a code.
func (s *Server) resetTwoFactor(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	targetID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	err = s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate, targetID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := s.requireLocalAdminTx(r, tx, me, "turn off the two-step verification of another person"); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var isBot bool
		if err := tx.QueryRow(r.Context(), `SELECT is_bot FROM users WHERE id = $1 AND NOT bot_deleted`, targetID).Scan(&isBot); err != nil {
			return err // no row is a 404
		}
		if isBot {
			return errNotFound
		}
		if targetID == me.ID {
			return newError(http.StatusConflict, "turn off your own two-step verification in your security settings, or ask another admin")
		}
		isOn, err := twoFactorIsOn(r.Context(), tx, targetID)
		if err != nil {
			return err
		}
		if !isOn {
			return errTwoFactorIsOff
		}
		if err := deleteLoginChallenges(r.Context(), tx, targetID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM two_factor_recovery_codes WHERE user_id = $1`, targetID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM user_two_factor WHERE user_id = $1`, targetID); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{Kind: auditTwoFactorReset, TargetType: auditTargetUser, TargetID: targetID})
	})
	if err != nil {
		return err
	}
	// The wrong codes that locked the person out no longer count.
	s.twoFactorWrongByAccount.clear(targetID)
	s.twoFactorWrongDaily.clear(targetID)
	s.twoFactorStartsByAccount.clear(targetID)
	s.mailTwoFactorNotice(targetID, templates.TwoFactorNotice{Event: templates.TwoFactorResetByAdmin})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteStaleEnrolments is the hourly sweep of setups that were never confirmed with a code: the
// pending secret of such a row is of no use and need not stay.
func (s *Server) deleteStaleEnrolments(ctx context.Context) (int64, error) {
	var total int64
	for {
		tag, err := s.db.Exec(ctx,
			`DELETE FROM user_two_factor WHERE user_id IN
			 (SELECT user_id FROM user_two_factor WHERE enabled_at IS NULL AND created_at <= now() - make_interval(secs => $1)
			  LIMIT $2 FOR UPDATE SKIP LOCKED)`,
			pendingEnrolmentLifetime.Seconds(), sessionSweepBatch)
		total += tag.RowsAffected()
		if err != nil || tag.RowsAffected() < sessionSweepBatch {
			return total, err
		}
	}
}

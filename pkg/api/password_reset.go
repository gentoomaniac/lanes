package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

const (
	resetTokenTTL = time.Hour

	resetMailsPerUserPerHour  = 3
	resetRequestsPerIPPerHour = 20
	// resetAttemptsPerIPPerHour limits POST /api/auth/reset, which costs a bcrypt hash.
	resetAttemptsPerIPPerHour = 20

	// maxEmailBytes is the longest email address (RFC 5321); longer input is refused before it
	// becomes a map key.
	maxEmailBytes = 254
	// resetTokenLength is the length of a base64url encoded newToken.
	resetTokenLength = 43
)

var (
	errTooManyRequests = newError(http.StatusTooManyRequests, "too many requests, try again later")
	errInvalidReset    = badRequest("this reset link is invalid or has expired")
	// errDeactivated is also what the admin gets for a reset link to a deactivated account.
	errDeactivated = newError(http.StatusConflict, "this account is deactivated")
)

func (s *Server) registerPasswordResetRoutes() {
	s.routeOpen("POST /api/auth/forgot", s.forgotPassword)
	s.routeOpen("POST /api/auth/reset", s.resetPassword)
	s.routeAuthed("POST /api/admin/users/{id}/reset-link", s.sendResetLink)
}

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

// forgotPassword mails a reset link to the account with this address, if there is an active one.
// It answers 202 with the same body whether or not it found one, and does the lookup and the
// sending in the background, so neither the answer nor its timing tells whether the address is
// registered. Only the limit per client address can answer differently, and it does not depend
// on the address asked about.
func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request, _ *user) error {
	var body forgotPasswordRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	email := normalizeEmail(body.Email)
	if !strings.Contains(email, "@") || len(email) > maxEmailBytes {
		return badRequest("email is not valid")
	}
	m, err := s.loadMailer(r.Context())
	if err != nil {
		return err
	}
	if m == nil {
		return errNotFound
	}
	address := s.clientIP(r)
	if !s.resetByIP.allow(address, 1) {
		return errTooManyRequests
	}
	s.workers.start("password reset mail", func() { s.mailPasswordReset(m, email, address) })
	writeJSON(w, http.StatusAccepted, statusResponse{Status: "If an account with this address exists, a reset link is on its way."})
	return nil
}

func (s *Server) mailPasswordReset(m *mailer, email, address string) {
	ctx, cancel := context.WithTimeout(withClientAddress(s.ctx, address), mailSendTimeout)
	defer cancel()
	var userID, name string
	err := s.db.QueryRow(ctx, `SELECT id, name FROM users WHERE lower(email) = $1 AND NOT deactivated AND NOT is_bot`, email).Scan(&userID, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		log.Error().Err(err).Msg("look up the account for a password reset")
		return
	}
	// Counted per account, not per typed address, so made-up addresses cannot fill the limiter.
	if !s.resetByUser.allow(userID, 1) {
		return
	}
	var token string
	err = s.inTxPlanned(ctx, txPlan{Users: rowLocks{userID: lockNoKeyUpdate}}, func(tx pgx.Tx) (err error) {
		token, err = issueResetToken(ctx, tx, userID)
		return err
	})
	if errors.Is(err, errDeactivated) {
		return
	}
	if err != nil {
		log.Error().Err(err).Msg("create a password reset token")
		return
	}
	if err := sendResetMail(ctx, m, email, name, token); err != nil {
		log.Warn().Err(err).Str("user", userID).Msg("password reset mail failed")
	}
}

// issueResetToken stores a new token for the user, replacing the one they had, and returns its
// secret. Only the hash is stored. The user row is locked by the caller's plan and checked first, like login does, so a
// request that waited cannot issue a token for an account deactivated meanwhile. A token issued
// right after a password change is accepted: the user asked for the reset before changing it.
func issueResetToken(ctx context.Context, tx pgx.Tx, userID string) (string, error) {
	var isDeactivated bool
	if err := tx.QueryRow(ctx, `SELECT deactivated FROM users WHERE id = $1`, userID).Scan(&isDeactivated); err != nil {
		return "", err
	}
	if isDeactivated {
		return "", errDeactivated
	}
	token, err := newToken()
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO password_resets (token_hash, user_id, expires_at) VALUES ($1, $2, now() + make_interval(secs => $3))
		 ON CONFLICT (user_id) DO UPDATE SET token_hash = $1, expires_at = excluded.expires_at`,
		hashToken(token), userID, resetTokenTTL.Seconds())
	if err != nil {
		return "", err
	}
	// Anonymous when the person asked for it, the admin's account when an admin sent the link.
	return token, recordAudit(ctx, tx, auditEntry{Kind: auditResetRequested, TargetType: auditTargetUser, TargetID: userID})
}

// sendResetMail mails the link that lets the user choose a new password.
func sendResetMail(ctx context.Context, m *mailer, to, name, token string) error {
	msg, err := templates.PasswordReset(m.site(), name, m.link("/reset-password?token="+url.QueryEscape(token)))
	if err != nil {
		return err
	}
	msg.To = to
	return m.Send(ctx, msg)
}

type resetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// resetPassword sets a new password with the token from the mail. The token works once; the new
// password ends every session and API token, like an admin's reset does, and also unlinks the
// external logins (Google, GitHub, OIDC) and ends the tokens of the personal bots of the account.
func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request, _ *user) error {
	var body resetPasswordRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	// Everything cheap comes before bcrypt, so this route cannot be used to burn CPU: a malformed
	// token, an unknown token or a client over its limit never reaches it.
	if !isTokenShaped(body.Token) {
		return errInvalidReset
	}
	if !s.resetAttemptsByIP.allow(s.clientIP(r), 1) {
		return errTooManyRequests
	}
	// Checked before the token is used, so a too short password does not burn the link.
	if err := checkPassword(body.Password); err != nil {
		return err
	}
	// The user row is locked before the token is deleted, the order every other writer uses. The
	// user is read from the token first, and the token read again under the lock. An unknown
	// token is refused before the password is hashed.
	var plannedUserID string
	plan := func() (txPlan, error) {
		err := s.db.QueryRow(r.Context(), `SELECT user_id FROM password_resets WHERE token_hash = $1 AND expires_at > now()`,
			hashToken(body.Token)).Scan(&plannedUserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return txPlan{}, errInvalidReset
		}
		return txPlan{Users: rowLocks{plannedUserID: lockUpdate}}, err
	}
	if _, err := plan(); err != nil {
		return err
	}
	hash, err := s.hashPassword(r.Context(), body.Password)
	if err != nil {
		return err
	}
	var email string
	err = s.inTxReplanned(withoutAuthentication(r.Context()), plan, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(r.Context(), `SELECT user_id FROM password_resets WHERE token_hash = $1`, hashToken(body.Token)).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalidReset
		}
		if err != nil {
			return err
		}
		if !strings.EqualFold(userID, plannedUserID) {
			return errPlanStale
		}
		var isDeactivated bool
		if err := tx.QueryRow(r.Context(), `SELECT deactivated FROM users WHERE id = $1`, userID).Scan(&isDeactivated); err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(),
			`DELETE FROM password_resets WHERE token_hash = $1 AND expires_at > now() RETURNING user_id`,
			hashToken(body.Token)).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) || isDeactivated {
			return errInvalidReset
		}
		if err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(),
			`UPDATE users SET password_hash = $2, must_change_password = false WHERE id = $1 RETURNING email`,
			userID, hash).Scan(&email)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
			return err
		}
		if err := revokeAPITokens(r.Context(), tx, userID); err != nil {
			return err
		}
		// The link proved the mailbox, not who registered the account: someone who signed up
		// with this address first may have linked a login of their own or made a bot.
		unlinked, err := tx.Query(r.Context(), `DELETE FROM external_identities WHERE user_id = $1 RETURNING provider`, userID)
		if err != nil {
			return err
		}
		unlinkedProviders, err := pgx.CollectRows(unlinked, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if err := revokeBotTokensOf(r.Context(), tx, userID); err != nil {
			return err
		}
		// Invite links the squatter made would otherwise let their friends register later.
		invites, err := tx.Exec(r.Context(), `UPDATE invites SET revoked_at = now() WHERE created_by = $1 AND revoked_at IS NULL`, userID)
		if err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			ActorID: userID, Kind: auditPasswordReset, TargetType: auditTargetUser, TargetID: userID,
			Details: map[string]any{
				"sessions_revoked": true, "tokens_revoked": true, "bot_tokens_revoked": true,
				"identities_unlinked": unlinkedProviders, "invites_revoked": invites.RowsAffected(),
			},
		})
		if err != nil {
			return err
		}
		return notifyUserRevoked(r.Context(), tx, userID)
	})
	if err != nil {
		return err
	}
	// The link proved the owner's access to the mailbox, so the failed logins that locked them
	// out no longer count.
	s.loginByAccount.clear(accountKey(email))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// isTokenShaped tells whether s can be a token made by newToken, without touching the database.
func isTokenShaped(s string) bool {
	if len(s) != resetTokenLength {
		return false
	}
	for _, c := range s {
		isBase64URL := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
		if !isBase64URL {
			return false
		}
	}
	return true
}

// sendResetLink is the admin's password reset while email is on: the user gets a link and chooses
// the password, so no one else ever knows it. The user's sessions stay until the link is used.
func (s *Server) sendResetLink(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	targetID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	m, err := s.requireMailer(r.Context())
	if err != nil {
		return err
	}
	if !s.mailLimit.allow(me.ID, 1) {
		return errTooManyMails
	}
	var email, name, token string
	// Both users, in id order, with the strongest lock the steps below need: two admins sending
	// each other a link would otherwise each hold a share lock on themselves and wait for the
	// update lock on the other.
	err = s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate, targetID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(), `SELECT email, name FROM users WHERE id = $1 AND NOT is_bot`, targetID).Scan(&email, &name)
		if err != nil {
			return err
		}
		token, err = issueResetToken(r.Context(), tx, targetID)
		return err
	})
	if err != nil {
		return err
	}
	if err := sendResetMail(r.Context(), m, email, name, token); err != nil {
		log.Warn().Err(err).Str("user", targetID).Msg("password reset mail failed")
		return newError(http.StatusBadGateway, fmt.Sprintf("could not send the mail: %v", err))
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

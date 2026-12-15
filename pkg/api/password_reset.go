package api

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

const (
	resetTokenTTL = time.Hour

	resetMailsPerUserPerHour  = 3
	resetRequestsPerIPPerHour = 20
	// resetAttemptsPerIPPerHour limits POST /api/auth/reset, which costs a bcrypt hash.
	resetAttemptsPerIPPerHour = 20
	// maxConcurrentResets bounds the bcrypt hashes that /api/auth/reset runs at the same time.
	maxConcurrentResets = 4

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
	if !s.resetByIP.allow(clientIP(r), 1) {
		return errTooManyRequests
	}
	go s.mailPasswordReset(m, email)
	writeJSON(w, http.StatusAccepted, statusResponse{Status: "If an account with this address exists, a reset link is on its way."})
	return nil
}

// clientIP is the address of the client. Behind the nginx of the deployment the last entry of
// X-Forwarded-For is the one nginx added; without a proxy a client can fake it, which only lets it
// dodge its own limit (the limit per email address still holds).
func clientIP(r *http.Request) string {
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		return strings.TrimSpace(forwarded[strings.LastIndex(forwarded, ",")+1:])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) mailPasswordReset(m *mailer, email string) {
	ctx, cancel := context.WithTimeout(s.ctx, mailSendTimeout)
	defer cancel()
	var userID, name string
	err := s.db.QueryRow(ctx, `SELECT id, name FROM users WHERE lower(email) = $1 AND NOT deactivated`, email).Scan(&userID, &name)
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
	err = s.inTx(ctx, func(tx pgx.Tx) (err error) {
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
	if err := m.Send(ctx, resetMail(m, email, name, token)); err != nil {
		log.Warn().Err(err).Str("user", userID).Msg("password reset mail failed")
	}
}

// issueResetToken stores a new token for the user, replacing the one they had, and returns its
// secret. Only the hash is stored. The user row is locked and checked first, like login does, so a
// request that waited cannot issue a token for an account deactivated meanwhile. A token issued
// right after a password change is accepted: the user asked for the reset before changing it.
func issueResetToken(ctx context.Context, tx pgx.Tx, userID string) (string, error) {
	var isDeactivated bool
	if err := tx.QueryRow(ctx, `SELECT deactivated FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID).Scan(&isDeactivated); err != nil {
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
	return token, err
}

func resetMail(m *mailer, to, name, token string) mail.Message {
	link := m.link("/reset-password?token=" + url.QueryEscape(token))
	return mail.Message{
		To:      to,
		Subject: "Reset your Lanes password",
		Text: fmt.Sprintf("Hello %s,\n\nuse this link within one hour to choose a new password:\n%s\n\n"+
			"If you did not ask for this, ignore this mail: your password stays as it is.\n", name, link),
		HTML: fmt.Sprintf(`<p>Hello %s,</p><p><a href="%s">Choose a new password</a> within one hour.</p>`+
			`<p>If you did not ask for this, ignore this mail: your password stays as it is.</p>`,
			html.EscapeString(name), html.EscapeString(link)),
	}
}

type resetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// resetPassword sets a new password with the token from the mail. The token works once; the new
// password ends every session, like an admin's reset does.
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
	if !s.resetAttemptsByIP.allow(clientIP(r), 1) {
		return errTooManyRequests
	}
	// Checked before the token is used, so a too short password does not burn the link.
	if err := checkPassword(body.Password); err != nil {
		return err
	}
	var isKnown bool
	err := s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM password_resets WHERE token_hash = $1 AND expires_at > now())`,
		hashToken(body.Token)).Scan(&isKnown)
	if err != nil {
		return err
	}
	if !isKnown {
		return errInvalidReset
	}
	select {
	case s.resetSlots <- struct{}{}:
		defer func() { <-s.resetSlots }()
	case <-r.Context().Done():
		return r.Context().Err()
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// The user row is locked before the token is deleted, the order every other writer uses.
		var userID string
		err := tx.QueryRow(r.Context(), `SELECT user_id FROM password_resets WHERE token_hash = $1`, hashToken(body.Token)).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalidReset
		}
		if err != nil {
			return err
		}
		var isDeactivated bool
		if err := tx.QueryRow(r.Context(), `SELECT deactivated FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&isDeactivated); err != nil {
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
		if _, err := tx.Exec(r.Context(),
			`UPDATE users SET password_hash = $2, must_change_password = false WHERE id = $1`, userID, string(hash)); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
			return err
		}
		if err := revokeAPITokens(r.Context(), tx, userID); err != nil {
			return err
		}
		return notifyUserRevoked(r.Context(), tx, userID)
	})
	if err != nil {
		return err
	}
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
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// Both users at once, in id order, with the strongest lock the two steps below need:
		// two admins sending each other a link would otherwise each hold a share lock on
		// themselves and wait for the update lock on the other.
		if err := lockUsers(r.Context(), tx, lockNoKeyUpdate, me.ID, targetID); err != nil {
			return err
		}
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(), `SELECT email, name FROM users WHERE id = $1`, targetID).Scan(&email, &name)
		if err != nil {
			return err
		}
		token, err = issueResetToken(r.Context(), tx, targetID)
		return err
	})
	if err != nil {
		return err
	}
	if err := m.Send(r.Context(), resetMail(m, email, name, token)); err != nil {
		log.Warn().Err(err).Str("user", targetID).Msg("password reset mail failed")
		return newError(http.StatusBadGateway, fmt.Sprintf("could not send the mail: %v", err))
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

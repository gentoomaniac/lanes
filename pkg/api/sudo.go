package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// sudoWindow is how long a session counts as having just confirmed its password.
const sudoWindow = 10 * time.Minute

var (
	errPasswordRequired = &apiError{status: http.StatusForbidden, message: "confirm your password to do this", code: "password_required"}
	errWrongPassword    = &apiError{status: http.StatusForbidden, message: "the password is wrong", code: "wrong_password"}
)

type sudoRequest struct {
	Password string `json:"password"`
}

type sudoResponse struct {
	SudoUntil time.Time `json:"sudo_until"`
}

func (s *Server) registerSudoRoutes() {
	s.routeAuthed("POST /api/me/sudo", s.enterSudo)
}

// enterSudo checks the password and opens the sudo window of the session. Sensitive actions
// (see requireSudoTx) fail with password_required until then, so that a stolen session cannot
// mint API tokens, publish boards or hand out admin rights.
//
// The password is verified and the window opened in one transaction under a share lock on the
// user row, so a password change cannot run in between and leave a window the old password
// opened. The session secret is replaced when the window opens: a copy of the old cookie that
// was stolen earlier does not inherit the window. Other tabs of the browser share the cookie jar
// and send the new cookie with their next request; open event streams end at their next ping
// and the browser reconnects them.
func (s *Server) enterSudo(w http.ResponseWriter, r *http.Request, me *user) error {
	var body sudoRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Password == "" {
		return badRequest("password is required")
	}
	if err := s.takePasswordCheck(me.ID); err != nil {
		return err
	}
	release, err := s.acquireHashSlot(r.Context())
	if err != nil {
		return err
	}
	defer release()
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return errUnauthorized
	}
	var newSecret string
	var until, expires time.Time
	err = s.inTx(withSessionWrite(r.Context()), func(tx pgx.Tx) error {
		var hash string
		err := tx.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1 AND NOT deactivated`, me.ID).Scan(&hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnauthorized
		}
		if err != nil {
			return err
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(body.Password)) != nil {
			return errWrongPassword
		}
		newSecret, until, expires, err = openSudoWindow(r.Context(), tx, me.ID, "", cookie.Value)
		if err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditSudo, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"method": "password"},
		})
	})
	if errors.Is(err, errWrongPassword) {
		s.auditRefusal(r.Context(), auditEntry{Kind: auditSudoFailed, TargetType: auditTargetUser, TargetID: me.ID})
	}
	if err != nil {
		return err
	}
	s.setSessionCookie(w, newSecret, expires)
	writeJSON(w, http.StatusOK, sudoResponse{SudoUntil: until})
	return nil
}

// openSudoWindow opens the sudo window of the session the cookie value belongs to and replaces
// the session's secret, which the caller sets as the new cookie. Only the current secret opens
// the window. The row lock makes a logout that races this either come first (nothing is found
// and no cookie is set) or wait and delete the session under its previous secret. A sessionID
// ("" for any) names the one session that may be opened: a re-authentication started in a
// session that has ended must not open the window of a later one.
func openSudoWindow(ctx context.Context, tx pgx.Tx, userID, sessionID, cookieValue string) (newSecret string, until, expires time.Time, err error) {
	if newSecret, err = newToken(); err != nil {
		return "", time.Time{}, time.Time{}, err
	}
	var sessionKey []byte
	err = tx.QueryRow(ctx,
		`SELECT token_hash FROM sessions WHERE token_hash = $1 AND user_id = $2 AND ($3 = '' OR id::text = $3) AND expires_at > now() FOR UPDATE`,
		hashToken(cookieValue), userID, sessionID).Scan(&sessionKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, time.Time{}, errUnauthorized
	}
	if err != nil {
		return "", time.Time{}, time.Time{}, err
	}
	err = tx.QueryRow(ctx,
		`UPDATE sessions SET prev_secret_hash = token_hash, prev_valid_until = now() + make_interval(secs => $3),
		        token_hash = $4, sudo_until = now() + make_interval(secs => $5)
		 WHERE token_hash = $1 AND user_id = $2 RETURNING sudo_until, expires_at`,
		sessionKey, userID, sessionGrace.Seconds(), hashToken(newSecret), sudoWindow.Seconds()).Scan(&until, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, time.Time{}, errUnauthorized
	}
	return newSecret, until, expires, err
}

// requireSudoTx fails with password_required unless the request's session confirmed the password
// within sudoWindow. It runs inside the write transaction, after the user locks of the lock order
// (users, teams, boards): the share lock on the actor keeps a password reset or deactivation from
// running between this check and the write, and the session must still be live. An API token is
// exempt: it is the credential, and minting one needs sudo.
func requireSudoTx(r *http.Request, tx pgx.Tx, me *user) error {
	if tokenIDOf(r) != "" {
		return nil
	}
	var isActive bool
	err := tx.QueryRow(r.Context(), `SELECT NOT deactivated FROM users WHERE id = $1`, me.ID).Scan(&isActive)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isActive) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return errUnauthorized
	}
	var isSudo bool
	err = tx.QueryRow(r.Context(),
		`SELECT coalesce(token_hash = $1 AND sudo_until > now(), false) FROM sessions
		 WHERE `+secretMatches("$1")+` AND user_id = $2 AND expires_at > now()`,
		hashToken(cookie.Value), me.ID).Scan(&isSudo)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	if !isSudo {
		return errPasswordRequired
	}
	return nil
}

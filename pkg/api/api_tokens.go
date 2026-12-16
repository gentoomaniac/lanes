package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

const (
	// apiTokenPrefix marks a bearer value as ours, so that secret scanners can find leaked ones.
	apiTokenPrefix = "lanes_"
	// displayPrefixLength is how much of a token is kept in the clear to tell tokens apart.
	displayPrefixLength = len(apiTokenPrefix) + 4

	maxActiveAPITokens = 50
	maxAPITokenName    = 100
	maxAPITokenDays    = 3650

	tokenRequestsPerWindow = 600
	tokenRateWindow        = time.Minute
	// lastUsedInterval is the least time between two writes of last_used_at for one token.
	lastUsedInterval = time.Minute
)

var errTokenNotAllowed = newError(http.StatusForbidden, "not available with an API token, log in instead")

// apiToken is a token as listed to its owner; the secret is only in the response that creates it.
type apiToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix" doc:"Start of the token, to tell tokens apart."`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// createdAPIToken is the response that creates a token: the only one with the secret.
type createdAPIToken struct {
	apiToken
	Token string `json:"token" doc:"The secret, lanes_... It cannot be read again."`
}

const apiTokenColumns = `id, name, prefix, created_at, expires_at, last_used_at`

func scanAPIToken(row pgx.Row) (apiToken, error) {
	var t apiToken
	err := row.Scan(&t.ID, &t.Name, &t.Prefix, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt)
	return t, err
}

func (s *Server) registerAPITokenRoutes() {
	s.routeAuthed("GET /api/me/tokens", s.listAPITokens)
	s.routeAuthed("POST /api/me/tokens", s.createAPIToken)
	s.routeAuthed("DELETE /api/me/tokens/{id}", s.revokeAPIToken)
}

// authResult says who a request is and how they proved it.
type authResult struct {
	// user is nil for a logged-out visitor.
	user *user
	// tokenID is set when an API token authenticated the request; the session cookie is then
	// not looked at at all.
	tokenID string
}

func (a authResult) usesToken() bool { return a.tokenID != "" }

type authContextKey struct{}

// withAuth keeps how the request authenticated on its context, for handlers that need to know.
func withAuth(r *http.Request, auth authResult) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), authContextKey{}, auth))
}

// tokenIDOf is the id of the API token that authenticated the request, empty for a session or
// a logged-out visitor.
func tokenIDOf(r *http.Request) string {
	auth, _ := r.Context().Value(authContextKey{}).(authResult)
	return auth.tokenID
}

// authenticate finds the user of the request. Without an Authorization header that is the
// session cookie. With one, only a valid `Bearer lanes_...` token counts: any other
// Authorization header (a bare "Bearer", another scheme, two headers, an unknown or expired
// token) is a 401 and never falls back to the cookie.
func (s *Server) authenticate(r *http.Request) (authResult, error) {
	headers := r.Header.Values("Authorization")
	if len(headers) == 0 {
		me, err := s.sessionUser(r)
		return authResult{user: me}, err
	}
	scheme, secret, _ := strings.Cut(headers[0], " ")
	if len(headers) > 1 || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(secret, apiTokenPrefix) {
		return authResult{}, errUnauthorized
	}
	// The token is looked up with its user, so the tokens of a deactivated user stop at once.
	var u user
	var tokenID string
	err := s.db.QueryRow(r.Context(),
		`SELECT `+userColumns+`, t.token_id
		 FROM (SELECT id AS token_id, user_id FROM api_tokens
		       WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())) t
		 JOIN users ON users.id = t.user_id AND NOT users.deactivated`,
		hashToken(secret)).Scan(&u.ID, &u.Email, &u.Name, &u.AvatarColor, &u.AvatarURL, &u.Theme, &u.IsAdmin, &u.CreatedAt,
		&u.MustChangePassword, &u.ColorTheme, &tokenID)
	if errors.Is(err, pgx.ErrNoRows) {
		return authResult{}, errUnauthorized
	}
	// A token never carries instance admin rights: admin settings, global link types and the
	// like need a login session.
	u.IsAdmin = false
	return authResult{user: &u, tokenID: tokenID}, err
}

// admitToken runs the checks that only apply to token requests: the routes a token may not use,
// the rate limit and the bookkeeping. It is not part of authenticate because the event stream
// repeats that on every ping.
func (s *Server) admitToken(w http.ResponseWriter, r *http.Request, tokenID string) error {
	if isSessionOnly(r.Pattern) {
		return errTokenNotAllowed
	}
	if !s.tokenLimit.allow(tokenID, 1) {
		w.Header().Set("Retry-After", strconv.Itoa(int(tokenRateWindow.Seconds())))
		return newError(http.StatusTooManyRequests, "too many requests, slow down")
	}
	_, err := s.db.Exec(r.Context(),
		`UPDATE api_tokens SET last_used_at = now()
		 WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - make_interval(secs => $2))`,
		tokenID, lastUsedInterval.Seconds())
	if err != nil {
		return err
	}
	// Never the secret: the token id is enough to find the token in the list.
	// The route pattern, not the path: paths can hold secrets (invite tokens).
	log.Info().Str("token", tokenID).Str("ip", s.clientIP(r)).Str("route", r.Pattern).Msg("api token request")
	return nil
}

// isSessionOnly is true for the routes that need a login session, since a stolen token must not
// be able to mint new tokens, change the password or act as an instance admin. Admins may
// use a token for everything else, with their normal rights.
func isSessionOnly(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	switch pattern {
	case "PATCH /api/me", "POST /api/me/sudo", "POST /api/auth/logout":
		return true
	}
	return strings.HasPrefix(path, "/api/me/tokens") || strings.HasPrefix(path, adminPrefix)
}

func (s *Server) listAPITokens(w http.ResponseWriter, r *http.Request, me *user) error {
	rows, err := s.db.Query(r.Context(),
		`SELECT `+apiTokenColumns+` FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC`, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	tokens := []apiToken{}
	for rows.Next() {
		t, err := scanAPIToken(rows)
		if err != nil {
			return err
		}
		tokens = append(tokens, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, tokens)
	return nil
}

type createAPITokenRequest struct {
	Name          string `json:"name" doc:"At most 100 bytes."`
	ExpiresInDays *int   `json:"expires_in_days" doc:"1 to 3650; null or absent for a token that never expires."`
}

func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createAPITokenRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > maxAPITokenName {
		return badRequest("name is required and at most " + strconv.Itoa(maxAPITokenName) + " bytes")
	}
	var expiresAt *time.Time
	if days := body.ExpiresInDays; days != nil {
		if *days < 1 || *days > maxAPITokenDays {
			return badRequest("expires_in_days must be between 1 and " + strconv.Itoa(maxAPITokenDays))
		}
		at := time.Now().Add(time.Duration(*days) * 24 * time.Hour)
		expiresAt = &at
	}
	secret, err := newToken()
	if err != nil {
		return err
	}
	secret = apiTokenPrefix + secret

	var created apiToken
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// The body may have stalled while an admin reset the password or deactivated the user.
		// Under the user row lock, the session and the account must still be in order.
		var mustChangePassword bool
		err := tx.QueryRow(r.Context(),
			`SELECT must_change_password FROM users WHERE id = $1 AND NOT deactivated FOR UPDATE`,
			me.ID).Scan(&mustChangePassword)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnauthorized
		}
		if err != nil {
			return err
		}
		hasLiveSession, err := hasSession(r, tx, me.ID)
		if err != nil {
			return err
		}
		if !hasLiveSession {
			return errUnauthorized
		}
		if mustChangePassword {
			return newError(http.StatusForbidden, errPasswordChangeRequired)
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var active int
		err = tx.QueryRow(r.Context(),
			`SELECT count(*) FROM api_tokens
			 WHERE user_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, me.ID).Scan(&active)
		if err != nil {
			return err
		}
		if active >= maxActiveAPITokens {
			return newError(http.StatusConflict, "too many API tokens, revoke one first")
		}
		created, err = scanAPIToken(tx.QueryRow(r.Context(),
			`INSERT INTO api_tokens (user_id, name, token_hash, prefix, expires_at) VALUES ($1, $2, $3, $4, $5)
			 RETURNING `+apiTokenColumns, me.ID, name, hashToken(secret), secret[:displayPrefixLength], expiresAt))
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAPIToken{created, secret})
	return nil
}

func (s *Server) revokeAPIToken(w http.ResponseWriter, r *http.Request, me *user) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// The id comes back from the database: the path may spell the UUID in upper case.
		var revokedID string
		err := tx.QueryRow(r.Context(),
			`UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL RETURNING id`,
			id, me.ID).Scan(&revokedID)
		if err != nil {
			return err // no row is a 404
		}
		// So that streams opened with the token end at once instead of at their next ping.
		return notifyUser(r.Context(), tx, userEvent{Type: "token.revoked", UserID: me.ID, TokenID: revokedID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// revokeAPITokens ends all tokens of a user, when their account is deactivated or a password is
// reset: whoever held the old credentials may hold a token too.
func revokeAPITokens(ctx context.Context, db execer, userID string) error {
	_, err := db.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}

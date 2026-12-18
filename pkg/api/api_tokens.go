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

const (
	tokenScopeRead  = "read"
	tokenScopeWrite = "write"
)

var errReadTokenCannotWrite = newError(http.StatusForbidden, "this token has the read scope and cannot change anything")

var errTokenNotAllowed = newError(http.StatusForbidden, "not available with an API token, log in instead")

// apiToken is a token as listed to its owner; the secret is only in the response that creates it.
type apiToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix" doc:"Start of the token, to tell tokens apart."`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Scope      string     `json:"scope" enum:"read,write" doc:"read tokens may only make GET and HEAD requests."`
}

// createdAPIToken is the response that creates a token: the only one with the secret.
type createdAPIToken struct {
	apiToken
	Token string `json:"token" doc:"The secret, lanes_... It cannot be read again."`
}

const apiTokenColumns = `id, name, prefix, created_at, expires_at, last_used_at, scope`

func scanAPIToken(row pgx.Row) (apiToken, error) {
	var t apiToken
	err := row.Scan(&t.ID, &t.Name, &t.Prefix, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt, &t.Scope)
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
	// sessionID is sessions.id of the cookie session that authenticated the request, empty for a
	// token or a logged-out visitor. It is stable while the secret rotates.
	sessionID string
	// sessionSecretHash is the hash of the session cookie that authenticated the request, nil
	// for a token or a logged-out visitor. Write transactions look the session up again with it.
	sessionSecretHash []byte
	// scope is the scope of the token: tokenScopeRead or tokenScopeWrite.
	scope string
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
	return authOf(r.Context()).tokenID
}

// authOf is how the request authenticated; the zero value for work that is not a request.
func authOf(ctx context.Context) authResult {
	auth, _ := ctx.Value(authContextKey{}).(authResult)
	return auth
}

// authenticate finds the user of the request. Without an Authorization header that is the
// session cookie. With one, only a valid `Bearer lanes_...` token counts: any other
// Authorization header (a bare "Bearer", another scheme, two headers, an unknown or expired
// token) is a 401 and never falls back to the cookie.
func (s *Server) authenticate(r *http.Request) (authResult, error) {
	headers := r.Header.Values("Authorization")
	if len(headers) == 0 {
		return s.sessionAuth(r)
	}
	scheme, secret, _ := strings.Cut(headers[0], " ")
	if len(headers) > 1 || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(secret, apiTokenPrefix) {
		return authResult{}, errUnauthorized
	}
	// The token is looked up with its user, so the tokens of a deactivated user stop at once.
	var u user
	var tokenID, scope string
	err := s.db.QueryRow(r.Context(),
		`SELECT `+userColumns+`, t.token_id, t.scope
		 FROM (SELECT id AS token_id, user_id, scope FROM api_tokens
		       WHERE token_hash = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())) t
		 JOIN users ON users.id = t.user_id AND NOT users.deactivated`,
		hashToken(secret)).Scan(append(u.scanTargets(), &tokenID, &scope)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return authResult{}, errUnauthorized
	}
	// A token never carries instance admin rights: admin settings, global link types and the
	// like need a login session.
	u.IsAdmin = false
	return authResult{user: &u, tokenID: tokenID, scope: scope}, err
}

// admitToken runs the checks that only apply to token requests: the routes a token may not use,
// the rate limit and the bookkeeping. It is not part of authenticate because the event stream
// repeats that on every ping.
func (s *Server) admitToken(w http.ResponseWriter, r *http.Request, auth authResult) error {
	tokenID := auth.tokenID
	if isSessionOnly(r.Pattern) {
		return errTokenNotAllowed
	}
	if auth.scope == tokenScopeRead && r.Method != http.MethodGet && r.Method != http.MethodHead {
		return errReadTokenCannotWrite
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
// be able to mint new tokens (its own or a bot's), change the password, download the personal data
// export, plant a push or mail receiver for the
// account's notifications or act as an instance admin. Admins may
// use a token for everything else, with their normal rights.
func isSessionOnly(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	switch pattern {
	case "PATCH /api/me", "POST /api/auth/logout", "POST /api/me/sign-out-everywhere":
		return true
	}
	return strings.HasPrefix(path, "/api/me/tokens") || strings.HasPrefix(path, "/api/me/identities") || strings.HasPrefix(path, "/api/me/sudo") || strings.HasPrefix(path, "/api/me/sessions") || strings.HasPrefix(path, "/api/me/two-factor") || strings.HasPrefix(path, "/api/me/export") || strings.HasPrefix(path, "/api/me/push") || strings.HasPrefix(path, emailPrefix) || strings.HasPrefix(path, notificationMailPrefix) || strings.HasPrefix(path, "/api/bots") || strings.HasPrefix(path, adminPrefix)
}

func (s *Server) listAPITokens(w http.ResponseWriter, r *http.Request, me *user) error {
	tokens, err := listAPITokensOf(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, tokens)
	return nil
}

// listAPITokensOf lists the active tokens of an account, a person or a bot.
func listAPITokensOf(ctx context.Context, db rowsQuerier, userID string) ([]apiToken, error) {
	rows, err := db.Query(ctx,
		`SELECT `+apiTokenColumns+` FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	tokens, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (apiToken, error) { return scanAPIToken(row) })
	if tokens == nil {
		tokens = []apiToken{}
	}
	return tokens, err
}

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

type createAPITokenRequest struct {
	Name          string `json:"name" doc:"At most 100 bytes."`
	ExpiresInDays *int   `json:"expires_in_days" doc:"1 to 3650; null or absent for a token that never expires."`
	Scope         string `json:"scope" enum:"read,write" doc:"Absent means write."`
}

// newAPIToken is a validated createAPITokenRequest with a fresh secret.
type newAPIToken struct {
	name      string
	expiresAt *time.Time
	scope     string
	secret    string
}

func (body createAPITokenRequest) validate() (newAPIToken, error) {
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > maxAPITokenName {
		return newAPIToken{}, badRequest("name is required and at most " + strconv.Itoa(maxAPITokenName) + " bytes")
	}
	var expiresAt *time.Time
	if days := body.ExpiresInDays; days != nil {
		if *days < 1 || *days > maxAPITokenDays {
			return newAPIToken{}, badRequest("expires_in_days must be between 1 and " + strconv.Itoa(maxAPITokenDays))
		}
		at := time.Now().Add(time.Duration(*days) * 24 * time.Hour)
		expiresAt = &at
	}
	scope := body.Scope
	if scope == "" {
		scope = tokenScopeWrite
	}
	if scope != tokenScopeRead && scope != tokenScopeWrite {
		return newAPIToken{}, badRequest("scope must be read or write")
	}
	secret, err := newToken()
	return newAPIToken{name: name, expiresAt: expiresAt, scope: scope, secret: apiTokenPrefix + secret}, err
}

// insertAPIToken stores the token for the account. The caller holds the lock on the account's
// row, which makes the count of active tokens exact.
func insertAPIToken(ctx context.Context, tx pgx.Tx, userID string, t newAPIToken) (apiToken, error) {
	var active int
	err := tx.QueryRow(ctx,
		`SELECT count(*) FROM api_tokens
		 WHERE user_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, userID).Scan(&active)
	if err != nil {
		return apiToken{}, err
	}
	if active >= maxActiveAPITokens {
		return apiToken{}, newError(http.StatusConflict, "too many API tokens, revoke one first")
	}
	created, err := scanAPIToken(tx.QueryRow(ctx,
		`INSERT INTO api_tokens (user_id, name, token_hash, prefix, expires_at, scope) VALUES ($1, $2, $3, $4, $5, $6)
		 RETURNING `+apiTokenColumns, userID, t.name, hashToken(t.secret), t.secret[:displayPrefixLength], t.expiresAt, t.scope))
	if err != nil {
		return apiToken{}, err
	}
	// The id and the prefix that the token list shows identify it; the secret is never kept.
	err = recordAudit(ctx, tx, auditEntry{
		Kind: auditTokenCreated, TargetType: auditTargetToken, TargetID: created.ID,
		Details: map[string]any{"owner_id": userID, "name": created.Name, "scope": created.Scope, "expires_at": created.ExpiresAt},
	})
	return created, err
}

func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createAPITokenRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	token, err := body.validate()
	if err != nil {
		return err
	}
	var created apiToken
	// The lock on the user row also makes the count of active tokens exact.
	err = s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		// The body may have stalled while an admin reset the password or deactivated the user.
		// Under the user row lock, the session and the account must still be in order.
		var mustChangePassword bool
		err := tx.QueryRow(r.Context(),
			`SELECT must_change_password FROM users WHERE id = $1 AND NOT deactivated`,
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
		if err := requireFactorSessionTx(r, tx, me); err != nil {
			return err
		}
		created, err = insertAPIToken(r.Context(), tx, me.ID, token)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAPIToken{created, token.secret})
	return nil
}

func (s *Server) revokeAPIToken(w http.ResponseWriter, r *http.Request, me *user) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		return revokeAPITokenOf(r.Context(), tx, me.ID, id)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// revokeAPITokenOf revokes one token of the account; a token of another account is a 404.
func revokeAPITokenOf(ctx context.Context, tx pgx.Tx, userID, tokenID string) error {
	// The id comes back from the database: the path may spell the UUID in upper case.
	var revokedID string
	err := tx.QueryRow(ctx,
		`UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL RETURNING id`,
		tokenID, userID).Scan(&revokedID)
	if err != nil {
		return err // no row is a 404
	}
	if err := recordAudit(ctx, tx, auditEntry{
		Kind: auditTokenRevoked, TargetType: auditTargetToken, TargetID: revokedID,
		Details: map[string]any{"owner_id": userID},
	}); err != nil {
		return err
	}
	// So that streams opened with the token end at once instead of at their next ping.
	return notifyUser(ctx, tx, userEvent{Type: eventTokenRevoked, UserID: userID, TokenID: revokedID})
}

// revokeAPITokens ends all tokens of a user, when their account is deactivated or a password is
// reset: whoever held the old credentials may hold a token too.
func revokeAPITokens(ctx context.Context, db execer, userID string) error {
	_, err := db.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}

// endedAccess is what endAllAccess removed, for the audit entry of the caller.
type endedAccess struct {
	sessions          int64
	invites           int64
	unlinkedProviders []string
}

// endAllAccess takes back every way into an account except its password: the sessions, the API
// tokens, the tokens of the person's bots, the invite links they made, the reset links and the
// pending second login steps issued before (a redemption rechecks its token under the user lock,
// so it fails once this commits), and with unlinkIdentities the linked logins. The caller holds the
// user's lock and records the audit entry, which differs by what else it did.
func endAllAccess(ctx context.Context, tx pgx.Tx, userID string, unlinkIdentities bool) (endedAccess, error) {
	var ended endedAccess
	if unlinkIdentities {
		unlinked, err := tx.Query(ctx, `DELETE FROM external_identities WHERE user_id = $1 RETURNING provider`, userID)
		if err != nil {
			return ended, err
		}
		if ended.unlinkedProviders, err = pgx.CollectRows(unlinked, pgx.RowTo[string]); err != nil {
			return ended, err
		}
	}
	sessions, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	if err != nil {
		return ended, err
	}
	ended.sessions = sessions.RowsAffected()
	if err := dropPushSubscriptions(ctx, tx, userID); err != nil {
		return ended, err
	}
	if err := revokeAPITokens(ctx, tx, userID); err != nil {
		return ended, err
	}
	if err := revokeBotTokensOf(ctx, tx, userID); err != nil {
		return ended, err
	}
	invites, err := tx.Exec(ctx, `UPDATE invites SET revoked_at = now() WHERE created_by = $1 AND revoked_at IS NULL`, userID)
	if err != nil {
		return ended, err
	}
	ended.invites = invites.RowsAffected()
	if _, err := tx.Exec(ctx, `DELETE FROM password_resets WHERE user_id = $1`, userID); err != nil {
		return ended, err
	}
	if err := deleteLoginChallenges(ctx, tx, userID); err != nil {
		return ended, err
	}
	return ended, notifyUserRevoked(ctx, tx, userID)
}

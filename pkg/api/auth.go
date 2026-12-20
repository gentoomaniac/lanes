package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookie = "lanes_session"
	sessionTTL    = 30 * 24 * time.Hour

	minPasswordLength = 8
	// bcrypt ignores everything after 72 bytes, and newer versions reject longer input.
	maxPasswordBytes = 72

	userSearchLimit = 20
)

type user struct {
	ID          string  `json:"id"`
	Email       string  `json:"email"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	Theme       string  `json:"theme" enum:"system,light,dark"`
	// ColorTheme is the user's own colour theme (see theme.go); empty follows the instance default.
	ColorTheme string `json:"color_theme"`
	// UseBoardThemes lets a board's own colour theme replace ColorTheme while its page is open.
	UseBoardThemes bool `json:"use_board_themes"`
	// ShowBoardBackgrounds off shows the plain page background instead of a board's colour or photo.
	ShowBoardBackgrounds bool `json:"show_board_backgrounds"`
	// ShowLinkPreviews is the user's choice to see link previews on cards; the server fetches them regardless.
	ShowLinkPreviews bool `json:"show_link_previews"`
	// CardsTable is the layout of the table of the cards page: "standard" or "compact".
	CardsTable string `json:"cards_table" enum:"standard,compact"`
	IsAdmin    bool   `json:"is_admin"`
	// IsBot marks an account that only exists for API tokens, see bots.go.
	IsBot     bool      `json:"is_bot"`
	CreatedAt time.Time `json:"created_at"`
	// MustChangePassword is set for accounts with a password an admin chose; until the user
	// replaces it, serve only allows the calls in allowedWhilePasswordChangeIsDue.
	MustChangePassword bool `json:"must_change_password"`
	// IsAdminViaSSO is set for the requester only, when their admin right of this request is one
	// that a group of the OIDC provider gave: it is no right to what outlasts the group (see
	// requireLocalAdminTx), which the page uses to leave out what it could not do.
	IsAdminViaSSO bool `json:"is_admin_via_sso,omitempty"`
}

// registrationLockID is the key of the advisory lock that serializes registrations.
const registrationLockID = 7_368_201

// noPasswordHash is the password hash of an account that signs in only through a provider: no
// password can match it (bots use it too). A password reset or change replaces it.
const noPasswordHash = "!"

// hasPasswordSQL is the SQL condition for an account with a password of its own.
const hasPasswordSQL = `password_hash <> '` + noPasswordHash + `'`

// userColumns is a var because the avatar URL is built by SQL; see avatarURLColumn. Scan it with user.scanTargets.
//
// Its is_admin leaves out an admin right that a group sync gave (users.admin_from_groups): that
// right counts only in a session of the OIDC provider, which sessionAuth alone decides, so a
// reader that forgets the rule fails closed.
var userColumns = userColumnsWith("(is_admin AND NOT admin_from_groups)")

// userColumnsWith is userColumns with isAdminExpr as the column that user.IsAdmin is scanned from.
func userColumnsWith(isAdminExpr string) string {
	return `id, email, name, avatar_color, ` + avatarURLColumn("") + `, theme, ` + isAdminExpr + `, is_bot, created_at, must_change_password, color_theme, use_board_themes, show_board_backgrounds, show_link_previews, cards_table`
}

// scanTargets are the fields userColumns selects, in its order: the one place that keeps a
// query of userColumns and its Scan in step. Append the targets of extra columns after them.
func (u *user) scanTargets() []any {
	return []any{&u.ID, &u.Email, &u.Name, &u.AvatarColor, &u.AvatarURL, &u.Theme, &u.IsAdmin, &u.IsBot, &u.CreatedAt, &u.MustChangePassword, &u.ColorTheme, &u.UseBoardThemes, &u.ShowBoardBackgrounds, &u.ShowLinkPreviews, &u.CardsTable}
}

func scanUser(row pgx.Row) (*user, error) {
	var u user
	err := row.Scan(u.scanTargets()...)
	return &u, err
}

func (s *Server) registerAuthRoutes() {
	s.routeOpen("GET /api/auth/registration", s.getRegistration)
	s.routeOpen("POST /api/auth/register", s.register)
	s.routeOpen("POST /api/auth/login", s.login)
	s.registerTwoFactorLoginRoutes()
	s.routeOpen("POST /api/auth/logout", s.logout)
	s.routeAuthed("GET /api/me", s.getMe)
	s.routeAuthed("PATCH /api/me", s.patchMe)
	s.routeAuthed("GET /api/users", s.searchUsers)
}

var errTooManyRegistrations = newError(http.StatusTooManyRequests, "too many sign-ups from this address, try again later")

type registerRequest struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
	// InviteToken is the secret of an invite link, see invites.go.
	InviteToken string `json:"invite_token"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request, _ *user) error {
	var body registerRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	// Counted before the validation and the hash, which costs a bcrypt run.
	attempt, isAllowed, _ := s.registrationsByAddress.reserve(addressBucket(s.clientIP(r)))
	if !isAllowed {
		return errTooManyRegistrations
	}
	if !attempt.isTracked() {
		s.throttleLog.warnLimiterFull("sign-up address")
	}
	signup, err := s.newAccount(r.Context(), body.Email, body.Name, body.Password)
	if err != nil {
		return err
	}

	// The first account becomes the instance admin and may register in every mode, so a fresh
	// install is never locked out. The advisory lock makes concurrent requests on an empty
	// instance take turns, so only one of them is the first.
	var created *user
	var session newSession
	origin := s.sessionOriginOf(r, authMethodPassword)
	plan, err := s.signupPlan(r.Context(), inviteHash(body.InviteToken))
	if err != nil {
		return err
	}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock($1)`, registrationLockID); err != nil {
			return err
		}
		isFirst, err := isFirstAccount(r.Context(), tx)
		if err != nil {
			return err
		}
		var invite claimedInvite
		if !isFirst {
			mode, err := s.registrationMode(r.Context(), tx)
			if err != nil {
				return err
			}
			if invite, err = claimInvite(r.Context(), tx, mode, inviteHash(body.InviteToken)); err != nil {
				return err
			}
		}
		created, err = scanUser(tx.QueryRow(r.Context(),
			`INSERT INTO users (email, name, password_hash, is_admin) VALUES ($1, $2, $3, $4)
			 RETURNING `+userColumns, signup.email, signup.name, signup.passwordHash, isFirst))
		if err != nil {
			return err
		}
		// The account never exists without its first session: it is a password session of a
		// brand-new account, so there is nothing to cap, and a second step enrolled right after
		// the commit finds it.
		session, err = createSession(r.Context(), tx, created.ID, origin)
		if err != nil {
			return err
		}
		details := map[string]any{"method": "password", "first_account": isFirst}
		if invite.ID != "" {
			details["invite_id"] = invite.ID
		}
		err = recordAudit(r.Context(), tx, auditEntry{ActorID: created.ID, Kind: auditAccountCreated, TargetType: auditTargetUser, TargetID: created.ID, Details: details})
		if err != nil || invite.TeamID == nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`,
			*invite.TeamID, created.ID)
		return err
	})
	if err != nil {
		return err
	}
	s.setSessionCookie(w, session.token, session.expires)
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func isFirstAccount(ctx context.Context, q querier) (bool, error) {
	var hasUsers bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&hasUsers)
	return !hasUsers, err
}

var errRegistrationClosed = newError(http.StatusForbidden, "registration is closed")

type registrationInfo struct {
	Mode           string `json:"mode" enum:"open,invite,admin"`
	IsFirstAccount bool   `json:"is_first_account"`
	MailEnabled    bool   `json:"mail_enabled"`
	// DefaultColorTheme is the instance's colour theme for people who picked none; empty is the
	// built-in Lanes theme. It is public so that the login page already wears it.
	DefaultColorTheme string `json:"default_color_theme"`
	// LoginProviders are the external providers the login page offers next to the password.
	LoginProviders []loginProvider `json:"login_providers"`
}

// getRegistration tells the login and register pages how people can sign up and whether the
// server can send mail (the login page then offers "Forgot password?").
func (s *Server) getRegistration(w http.ResponseWriter, r *http.Request, _ *user) error {
	mode, err := s.registrationMode(r.Context(), s.db)
	if err != nil {
		return err
	}
	isFirst, err := isFirstAccount(r.Context(), s.db)
	if err != nil {
		return err
	}
	mailConfig, err := s.loadMailSettings(r.Context(), s.db)
	if err != nil {
		return err
	}
	defaultColorTheme, err := s.defaultColorTheme(r.Context(), s.db)
	if err != nil {
		return err
	}
	loginProviders, err := s.loginProviders(r.Context(), s.db)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, registrationInfo{Mode: mode, IsFirstAccount: isFirst, MailEnabled: mailConfig.isEnabled(), DefaultColorTheme: defaultColorTheme, LoginProviders: loginProviders})
	return nil
}

// auditThrottledLogin records the first refusal of a limit key. The address is the point; the
// typed email is kept for failed logins only.
func (s *Server) auditThrottledLogin(ctx context.Context, attempt loginAttempt) {
	if attempt.isNewThrottle {
		s.auditRefusal(ctx, auditEntry{Kind: auditLoginThrottled, Details: map[string]any{"limit": attempt.throttledBy}})
	}
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *user) error {
	ip := s.clientIP(r)
	attempt, err := s.reserveLoginAddress(ip)
	if err != nil {
		s.auditThrottledLogin(r.Context(), attempt)
		return err
	}
	// Only a failed login stays counted, so a busy server or a right password gives the attempt
	// back. Logging in does not reset the count of the client address.
	countsAsFailedAttempt := true
	defer func() {
		if !countsAsFailedAttempt {
			s.refundLoginAttempt(attempt)
		}
	}()
	var body loginRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	account := accountKey(body.Email)
	// A bot has no password login, so its email counts as an unknown one. The lookup is the only
	// difference between the two kinds of email until the attempt is counted, and both answer
	// alike afterwards, so neither the answer nor its timing tells them apart.
	accountExists := func() (exists bool, err error) {
		err = s.db.QueryRow(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM users WHERE lower(email) = $1 AND NOT is_bot)`, normalizeEmail(body.Email)).Scan(&exists)
		return exists, err
	}
	if err := s.reserveLoginAccount(&attempt, account, ip, accountExists); err != nil {
		s.auditThrottledLogin(r.Context(), attempt)
		return err
	}
	unlock, err := s.loginLocks.acquire(r.Context(), account, s.hashSlotWait)
	if err != nil {
		countsAsFailedAttempt = false
		return err
	}
	defer unlock()
	release, err := s.acquireHashSlot(r.Context())
	if err != nil {
		countsAsFailedAttempt = false
		return err
	}
	defer release()
	var outcome loginOutcome
	err = s.inTx(withoutAuthentication(r.Context()), func(tx pgx.Tx) error {
		return s.checkPasswordLogin(r.Context(), tx, body, s.sessionOriginOf(r, authMethodPassword), &outcome)
	})
	countsAsFailedAttempt = !outcome.passwordMatched
	if outcome.failure != "" {
		s.metrics.loginRan("password", "failure")
		// Nothing of what was typed is kept, and an unknown address is written like a known one.
		s.auditRefusal(r.Context(), auditEntry{
			Kind: auditLoginFailed, TargetType: targetTypeOf(outcome.failedUserID, auditTargetUser), TargetID: outcome.failedUserID,
			Details: map[string]any{"reason": outcome.failure},
		})
	}
	if outcome.startRefusal != nil {
		s.metrics.twoFactorRefused("throttled")
		s.auditTwoFactorThrottled(r.Context(), *outcome.startRefusal, outcome.user.ID)
	}
	if err != nil {
		return err
	}
	if outcome.challengeToken != "" {
		// No login happened yet, so nothing is counted or audited as one; the second step does.
		s.setTwoFactorCookie(w, outcome.challengeToken)
		writeJSON(w, http.StatusAccepted, twoFactorRequired{TwoFactorRequired: true})
		return nil
	}
	s.metrics.loginRan("password", "success")
	s.setSessionCookie(w, outcome.session.token, outcome.session.expires)
	writeJSON(w, http.StatusOK, outcome.user)
	return nil
}

// loginOutcome is what checkPasswordLogin reports to login. It is shared by all attempts of a
// transaction that Postgres runs again: passwordMatched stays once it was set, the failure is
// reset by each attempt.
type loginOutcome struct {
	user    user
	session newSession
	// passwordMatched is whether the right password was given, whatever became of the account.
	passwordMatched bool
	// failure is why the login was refused, for the audit log; failedUserID is whose account it
	// was, empty for an unknown email.
	failure, failedUserID string
	// challengeToken is the secret of the second step that an account with two-step on gets
	// instead of a session; startsReserved says its starts were counted already, and startRefusal
	// which limit of the starts refused it.
	challengeToken string
	startsReserved bool
	startRefusal   *limitRefusal
}

// checkPasswordLogin finds the user by their email, checks the password and the account state
// and, if all is well, starts the session and audits the login.
func (s *Server) checkPasswordLogin(ctx context.Context, tx pgx.Tx, body loginRequest, origin sessionOrigin, outcome *loginOutcome) error {
	invalid := newError(http.StatusUnauthorized, "wrong email or password")
	// The user is found by the address: nobody is logged in, so no row is held when it is locked.
	allowLateLocks(tx)
	outcome.failure, outcome.failedUserID = "", ""
	u := &outcome.user
	var passwordHash string
	var isDeactivated bool
	// The row lock keeps a concurrent deactivation or password reset (FOR UPDATE, see patchUser)
	// from running between the checks below and the new session, which it would not delete. It
	// is NO KEY UPDATE rather than SHARE because two logins would deadlock upgrading a shared
	// lock for last_login_at.
	err := tx.QueryRow(ctx,
		`SELECT password_hash, deactivated, `+userColumns+` FROM users WHERE lower(email) = $1 AND NOT is_bot FOR NO KEY UPDATE`,
		normalizeEmail(body.Email)).Scan(append([]any{&passwordHash, &isDeactivated}, u.scanTargets()...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword([]byte(dummyPasswordHash), []byte(body.Password))
		outcome.failure = "unknown_email"
		return invalid
	}
	if err != nil {
		return err
	}
	if !passwordMatches(passwordHash, body.Password) {
		outcome.failure, outcome.failedUserID = "wrong_password", u.ID
		return invalid
	}
	outcome.passwordMatched = true
	if isDeactivated {
		outcome.failure, outcome.failedUserID = "deactivated", u.ID
		return newError(http.StatusForbidden, "this account is deactivated")
	}
	// Read under the user lock: a turn-off or a turn-on cannot race the decision.
	isTwoFactorOn, err := twoFactorIsOn(ctx, tx, u.ID)
	if err != nil {
		return err
	}
	if isTwoFactorOn {
		return s.startLoginChallenge(ctx, tx, u.ID, origin.ip, outcome)
	}
	outcome.session, err = createSession(ctx, tx, u.ID, origin)
	if err != nil {
		return err
	}
	return recordAudit(ctx, tx, auditEntry{
		ActorID: u.ID, Kind: auditLogin, TargetType: auditTargetUser, TargetID: u.ID,
		Details: map[string]any{"method": "password"},
	})
}

// logout ends the session. It answers 204, or 200 with the address that signs the browser out at
// the OIDC provider too when the session came from it and the setting is on.
func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ *user) error {
	var endSessionURL string
	if secret, ok := sessionSecretOf(r); ok {
		ended, err := s.endSession(r.Context(), secret)
		if err != nil {
			return err
		}
		if s.afterLogoutCommit != nil {
			s.afterLogoutCommit()
		}
		// After the commit: the local logout never depends on the provider.
		endSessionURL = s.endSessionURL(r.Context(), ended)
	}
	s.setSessionCookie(w, "", time.Unix(0, 0))
	if endSessionURL == "" {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	writeJSON(w, http.StatusOK, logoutAnswer{EndSessionURL: endSessionURL})
	return nil
}

// endSession deletes the session and records the logout. It returns the login at the OIDC
// provider that the session came from, nil for any other session. It does not use inTx, which
// checks the login first: a logout must work for a session that is about to end.
func (s *Server) endSession(ctx context.Context, cookieValue string) (*providerSession, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Lock the user before touching the session, as every other path does (a password reset locks
	// the user, then deletes its sessions); the audit row's foreign key would otherwise take the
	// user's lock after the session's and could deadlock with it.
	var userID string
	err = tx.QueryRow(ctx, `SELECT u.id FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE `+secretMatches("$1")+` FOR KEY SHARE OF u`, hashToken(cookieValue)).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The session row is locked before its login is read, so that a re-authentication that holds
	// it has committed its new session id and ID token by then. Database work only: the provider
	// is not asked inside this transaction.
	var sessionID string
	err = tx.QueryRow(ctx, `SELECT id FROM sessions WHERE `+secretMatches("$1")+` FOR UPDATE`, hashToken(cookieValue)).Scan(&sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ended, err := providerSessionOf(ctx, tx, sessionID)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sessionID)
	if err != nil {
		return nil, err
	}
	// Another connection that holds a copy of the cookie must lose its streams at once too.
	if err := notifyUser(ctx, tx, userEvent{Type: eventSessionEnded, UserID: userID, SessionID: sessionID}); err != nil {
		return nil, err
	}
	err = recordAudit(ctx, tx, auditEntry{ActorID: userID, Kind: auditLogout, TargetType: auditTargetUser, TargetID: userID})
	if err != nil {
		return nil, err
	}
	return ended, tx.Commit(ctx)
}

// targetTypeOf is the target type of a row that has a target only when the id is known.
func targetTypeOf(id, targetType string) string {
	if id == "" {
		return ""
	}
	return targetType
}

// userIsDeactivated tells whether the user is deactivated; a user that does not exist is an
// error (pgx.ErrNoRows).
func userIsDeactivated(ctx context.Context, q querier, userID string) (bool, error) {
	var isDeactivated bool
	err := q.QueryRow(ctx, `SELECT deactivated FROM users WHERE id = $1`, userID).Scan(&isDeactivated)
	return isDeactivated, err
}

// sessionSecretOf is the secret in the session cookie of the request, false for a request
// without one.
func sessionSecretOf(r *http.Request) (string, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	return cookie.Value, true
}

// sessionAuth authenticates the session cookie of the request: an empty result for a logged-out
// visitor.
func (s *Server) sessionAuth(r *http.Request) (authResult, error) {
	secret, ok := sessionSecretOf(r)
	if !ok {
		return authResult{}, nil
	}
	secretHash := hashToken(secret)
	u := &user{}
	var isGroupAdmin bool
	var sessionID string
	// The session is read in a CTE under other names, so that its id does not clash with the user's.
	err := s.db.QueryRow(r.Context(),
		`WITH live AS (SELECT id AS session_id, user_id AS session_user_id FROM sessions WHERE `+secretMatchesRow("$1")+` AND expires_at > now())
		 SELECT `+userColumns+`, (is_admin AND admin_from_groups), session_id FROM users
		 JOIN live ON id = session_user_id WHERE NOT deactivated`,
		secretHash).Scan(append(u.scanTargets(), &isGroupAdmin, &sessionID)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return authResult{}, nil
	}
	if err == nil && isGroupAdmin {
		u.IsAdmin, err = s.groupAdminApplies(r, s.db, u.ID)
		u.IsAdminViaSSO = u.IsAdmin
	}
	return authResult{user: u, sessionID: sessionID, sessionSecretHash: secretHash}, err
}

// sessionGrace is how long the previous secret of a session still works after sudo mode
// replaced it, for requests that were already on their way (see enterSudo).
const sessionGrace = time.Minute

// secretMatches is the SQL condition that the secret hash in the placeholder belongs to the
// session: its current secret, or the previous one within the grace.
func secretMatches(placeholder string) string {
	// coalesce: a session without a previous secret must not make NOT secretMatches NULL.
	return "(token_hash = " + placeholder + " OR coalesce(prev_secret_hash = " + placeholder + " AND prev_valid_until > now(), false))"
}

// secretMatchesRow is secretMatches for a WHERE clause that keeps the sessions it holds for. It
// is NULL, not false, for a session without a previous secret, which a WHERE treats alike, and
// that lets Postgres find the session in the two indexes on the secrets: the coalesce of
// secretMatches hides the second condition from them and makes every lookup a scan of the
// sessions (0.65 ms at a thousand sessions, 0.03 ms with this).
func secretMatchesRow(placeholder string) string {
	return "(token_hash = " + placeholder + " OR (prev_secret_hash = " + placeholder + " AND prev_valid_until > now()))"
}

// hasSession tells whether the request's session cookie is a live session of the user.
func hasSession(r *http.Request, q querier, userID string) (bool, error) {
	secret, ok := sessionSecretOf(r)
	if !ok {
		return false, nil
	}
	var found bool
	err := q.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM sessions WHERE `+secretMatchesRow("$1")+` AND user_id = $2 AND expires_at > now())`,
		hashToken(secret), userID).Scan(&found)
	return found, err
}

// stillAuthenticated is the lenient check open event streams repeat on every ping, in case a
// revocation event was missed: a database error does not end a stream that is already open.
func (s *Server) stillAuthenticated(r *http.Request) bool {
	auth, err := s.authenticate(r)
	return !errors.Is(err, errUnauthorized) && (err != nil || auth.user != nil)
}

// requireAuthenticated is the strict check that admits a new event stream: it fails closed, with
// errUnauthorized when the credential is gone and with the database error otherwise, so that no
// stream opens on a check that could not be made.
func (s *Server) requireAuthenticated(r *http.Request) error {
	auth, err := s.authenticate(r)
	if err != nil {
		return err
	}
	if auth.user == nil {
		return errUnauthorized
	}
	return nil
}

// execer is satisfied by both the pool and a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// expiredSessionsPerLogin bounds how many expired sessions a login deletes.
const expiredSessionsPerLogin = 100

// authMethodPassword is sessions.auth_method of a password sign-in; a sign-in through a provider
// stores the provider's id (google, github, or the id of the OIDC provider).
const authMethodPassword = "password"

// sessionOrigin is where a session was started, kept for the person's list of their sessions.
type sessionOrigin struct {
	// device is deviceLabel of the User-Agent, never the raw header.
	device string
	// ip is the client address, as clientIP sees it.
	ip string
	// method is authMethodPassword or the id of the provider.
	method string
	// passedSecondFactor is set by the second login step: the session is stamped with second_factor_at.
	passedSecondFactor bool
}

// sessionOriginOf describes the request that starts a session.
func (s *Server) sessionOriginOf(r *http.Request, method string) sessionOrigin {
	return sessionOrigin{device: deviceLabel(r.UserAgent()), ip: s.clientIP(r), method: method}
}

// newSession is the secret of a created session, which only the browser gets, and its expiry.
type newSession struct {
	token   string
	expires time.Time
}

// queryExecer is satisfied by both the pool and a transaction.
type queryExecer interface {
	execer
	querier
}

// maxLiveSessionsPerUser caps the live sessions of a person; the oldest by last use ends first.
// A script that logs in in a loop only ends its own sessions.
const maxLiveSessionsPerUser = 100

// createSession stores a new session for the user and returns its secret and expiry. At the cap
// it ends the person's least recently used live sessions, which needs the user's row lock that the
// callers hold, so that two sign-ins cannot both pass the cap.
func createSession(ctx context.Context, db queryExecer, userID string, origin sessionOrigin) (newSession, error) {
	token, err := newToken()
	if err != nil {
		return newSession{}, err
	}
	expires := time.Now().Add(sessionTTL)
	// A bounded batch that skips sessions a request holds locked, so a login never waits for one.
	if _, err := db.Exec(ctx, `DELETE FROM sessions WHERE token_hash IN
		(SELECT token_hash FROM sessions WHERE expires_at < now() LIMIT $1 FOR UPDATE SKIP LOCKED)`, expiredSessionsPerLogin); err != nil {
		return newSession{}, err
	}
	if err := endSessionsAtTheCap(ctx, db, userID); err != nil {
		return newSession{}, err
	}
	if _, err := db.Exec(ctx,
		`INSERT INTO sessions (token_hash, user_id, expires_at, device, created_ip, auth_method, second_factor_at)
		 VALUES ($1, $2, $3, $4, $5, $6, CASE WHEN $7 THEN now() END)`,
		hashToken(token), userID, expires, origin.device, origin.ip, origin.method, origin.passedSecondFactor); err != nil {
		return newSession{}, err
	}
	_, err = db.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, userID)
	return newSession{token: token, expires: expires}, err
}

// endSessionsAtTheCap deletes as many of the person's least recently used live sessions as the new
// one needs room for. Expired sessions do not count and are left to the bounded batch of
// createSession and the sweep: deleting them here would wait for rows that a request holds. The
// push subscriptions of an ended session go with it (cascade) and its event streams end after
// the commit.
func endSessionsAtTheCap(ctx context.Context, db queryExecer, userID string) error {
	rows, err := db.Query(ctx,
		`DELETE FROM sessions WHERE id IN (
		   SELECT id FROM sessions WHERE user_id = $1 AND expires_at > now()
		   ORDER BY coalesce(last_used_at, created_at), id
		   LIMIT greatest(0, (SELECT count(*) FROM sessions WHERE user_id = $1 AND expires_at > now()) - $2 + 1)
		 ) RETURNING id`, userID, maxLiveSessionsPerUser)
	if err != nil {
		return err
	}
	evicted, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, sessionID := range evicted {
		if err := notifyUser(ctx, db, userEvent{Type: eventSessionEnded, UserID: userID, SessionID: sessionID}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode,
	})
}

// newToken returns a random secret for a session or an invite link.
func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// hashToken is what the database stores: a leaked database must not reveal usable sessions.
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// account is a validated sign-up, ready to be inserted.
type account struct {
	email, name, passwordHash string
}

// maxUserNameRunes bounds a display name: it is copied into every comment, reaction list and
// chat message that names its author. The users table has the same limit as a CHECK.
const maxUserNameRunes = 100

// validUserName trims the name and checks that it is there and not longer than maxUserNameRunes.
func validUserName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", badRequest("name is required")
	}
	if utf8.RuneCountInString(name) > maxUserNameRunes {
		return "", badRequest("name must be at most " + strconv.Itoa(maxUserNameRunes) + " characters")
	}
	return name, nil
}

// newAccount validates what a new user types in and hashes the password.
func (s *Server) newAccount(ctx context.Context, email, name, password string) (account, error) {
	email = normalizeEmail(email)
	name, err := validUserName(name)
	if err != nil {
		return account{}, err
	}
	if !strings.Contains(email, "@") || len(email) > maxEmailBytes {
		return account{}, badRequest("email is not valid")
	}
	if err := checkPassword(password); err != nil {
		return account{}, err
	}
	hash, err := s.hashPassword(ctx, password)
	return account{email: email, name: name, passwordHash: hash}, err
}

func checkPassword(password string) error {
	if len(password) < minPasswordLength {
		return badRequest("password must be at least 8 characters")
	}
	if len(password) > maxPasswordBytes {
		return badRequest("password must be at most 72 bytes")
	}
	return nil
}

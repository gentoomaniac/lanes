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
	IsAdmin              bool `json:"is_admin"`
	// IsBot marks an account that only exists for API tokens, see bots.go.
	IsBot     bool      `json:"is_bot"`
	CreatedAt time.Time `json:"created_at"`
	// MustChangePassword is set for accounts with a password an admin chose; until the user
	// replaces it, serve only allows the calls in allowedWhilePasswordChangeIsDue.
	MustChangePassword bool `json:"must_change_password"`
}

// registrationLockID is the key of the advisory lock that serializes registrations.
const registrationLockID = 7_368_201

// noPasswordHash is the password hash of an account that signs in only through a provider: no
// password can match it (bots use it too). A password reset or change replaces it.
const noPasswordHash = "!"

// hasPasswordSQL is the SQL condition for an account with a password of its own.
const hasPasswordSQL = `password_hash <> '` + noPasswordHash + `'`

// userColumns is a var because the avatar URL is built by SQL; see avatarURLColumn. Scan it with user.scanTargets.
var userColumns = `id, email, name, avatar_color, ` + avatarURLColumn("") + `, theme, is_admin, is_bot, created_at, must_change_password, color_theme, use_board_themes, show_board_backgrounds`

// scanTargets are the fields userColumns selects, in its order: the one place that keeps a
// query of userColumns and its Scan in step. Append the targets of extra columns after them.
func (u *user) scanTargets() []any {
	return []any{&u.ID, &u.Email, &u.Name, &u.AvatarColor, &u.AvatarURL, &u.Theme, &u.IsAdmin, &u.IsBot, &u.CreatedAt, &u.MustChangePassword, &u.ColorTheme, &u.UseBoardThemes, &u.ShowBoardBackgrounds}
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
	if err := s.startSession(w, r, created.ID); err != nil {
		return err
	}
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
	isFailure := true
	defer func() {
		if !isFailure {
			s.refundLoginAttempt(attempt)
		}
	}()
	var body loginRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	invalid := newError(http.StatusUnauthorized, "wrong email or password")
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
		isFailure = false
		return err
	}
	defer unlock()
	var u user
	var token string
	var expires time.Time
	release, err := s.acquireHashSlot(r.Context())
	if err != nil {
		isFailure = false
		return err
	}
	defer release()
	var failure, failedUserID string
	err = s.inTx(withoutAuthentication(r.Context()), func(tx pgx.Tx) error {
		// The user is found by the address: nobody is logged in, so no row is held when it is locked.
		allowLateLocks(tx)
		failure, failedUserID = "", ""
		var passwordHash string
		var isDeactivated bool
		// The row lock keeps a concurrent deactivation or password reset (FOR UPDATE, see patchUser)
		// from running between the checks below and the new session, which it would not delete. It
		// is NO KEY UPDATE rather than SHARE because two logins would deadlock upgrading a shared
		// lock for last_login_at.
		err := tx.QueryRow(r.Context(),
			`SELECT password_hash, deactivated, `+userColumns+` FROM users WHERE lower(email) = $1 AND NOT is_bot FOR NO KEY UPDATE`,
			normalizeEmail(body.Email)).Scan(append([]any{&passwordHash, &isDeactivated}, u.scanTargets()...)...)
		if errors.Is(err, pgx.ErrNoRows) {
			_ = bcrypt.CompareHashAndPassword([]byte(dummyPasswordHash), []byte(body.Password))
			failure = "unknown_email"
			return invalid
		}
		if err != nil {
			return err
		}
		if !passwordMatches(passwordHash, body.Password) {
			failure, failedUserID = "wrong_password", u.ID
			return invalid
		}
		isFailure = false
		if isDeactivated {
			failure, failedUserID = "deactivated", u.ID
			return newError(http.StatusForbidden, "this account is deactivated")
		}
		token, expires, err = createSession(r.Context(), tx, u.ID)
		if err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			ActorID: u.ID, Kind: auditLogin, TargetType: auditTargetUser, TargetID: u.ID,
			Details: map[string]any{"method": "password"},
		})
	})
	if failure != "" {
		// Nothing of what was typed is kept, and an unknown address is written like a known one.
		s.auditRefusal(r.Context(), auditEntry{
			Kind: auditLoginFailed, TargetType: targetTypeOf(failedUserID, auditTargetUser), TargetID: failedUserID,
			Details: map[string]any{"reason": failure},
		})
	}
	if err != nil {
		return err
	}
	s.setSessionCookie(w, token, expires)
	writeJSON(w, http.StatusOK, u)
	return nil
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ *user) error {
	if secret, ok := sessionSecretOf(r); ok {
		if err := s.endSession(r.Context(), secret); err != nil {
			return err
		}
	}
	s.setSessionCookie(w, "", time.Unix(0, 0))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// endSession deletes the session and records the logout. It does not use inTx, which checks the
// login first: a logout must work for a session that is about to end.
func (s *Server) endSession(ctx context.Context, cookieValue string) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Lock the user before touching the session, as every other path does (a password reset locks
	// the user, then deletes its sessions); the audit row's foreign key would otherwise take the
	// user's lock after the session's and could deadlock with it.
	var userID string
	err = tx.QueryRow(ctx, `SELECT u.id FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE `+secretMatches("$1")+` FOR KEY SHARE OF u`, hashToken(cookieValue)).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE `+secretMatches("$1"), hashToken(cookieValue))
	if err != nil {
		return err
	}
	err = recordAudit(ctx, tx, auditEntry{ActorID: userID, Kind: auditLogout, TargetType: auditTargetUser, TargetID: userID})
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// targetTypeOf is the target type of a row that has a target only when the id is known.
func targetTypeOf(id, targetType string) string {
	if id == "" {
		return ""
	}
	return targetType
}

// meResponse is the user with their storage usage, which the profile shows.
type meResponse struct {
	*user
	// StorageUsedBytes is what the user uploaded, StorageLimitMB their quota in MiB (0: none).
	StorageUsedBytes int64 `json:"storage_used_bytes"`
	StorageLimitMB   int   `json:"storage_limit_mb"`
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request, me *user) error {
	usedBytes, limitMB, err := storageUsage(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, meResponse{user: me, StorageUsedBytes: usedBytes, StorageLimitMB: limitMB})
	return nil
}

type patchMeRequest struct {
	Name                 *string `json:"name"`
	Theme                *string `json:"theme" enum:"system,light,dark"`
	ColorTheme           *string `json:"color_theme" doc:"A colour theme string (a preset id or 2 or 3 #rrggbb colours); empty goes back to the instance default."`
	UseBoardThemes       *bool   `json:"use_board_themes" doc:"Off: a board's own colour theme never replaces mine."`
	ShowBoardBackgrounds *bool   `json:"show_board_backgrounds" doc:"Off: boards show the plain page background instead of their colour or photo."`
	AvatarColor          *string `json:"avatar_color"`
	Password             *string `json:"password"`
	CurrentPassword      string  `json:"current_password"`
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request, me *user) error {
	var body patchMeRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if me.MustChangePassword && body.Password == nil {
		return newError(http.StatusForbidden, errPasswordChangeRequired)
	}
	if body.Name != nil {
		name, err := validUserName(*body.Name)
		if err != nil {
			return err
		}
		body.Name = &name
	}
	if body.Theme != nil && *body.Theme != "system" && *body.Theme != "light" && *body.Theme != "dark" {
		return badRequest("theme must be system, light or dark")
	}
	if err := checkOptionalColor("avatar_color", body.AvatarColor); err != nil {
		return err
	}
	if body.ColorTheme != nil {
		colorTheme, err := normalizeColorTheme(*body.ColorTheme)
		if err != nil {
			return err
		}
		body.ColorTheme = &colorTheme
	}

	var newHash *string
	if body.Password != nil {
		if err := checkPassword(*body.Password); err != nil {
			return err
		}
		if err := s.takePasswordCheck(me.ID); err != nil {
			return err
		}
		// Held until the handler ends: the transaction below compares the passwords too.
		release, err := s.acquireHashSlot(r.Context())
		if err != nil {
			return err
		}
		defer release()
		hash, err := bcrypt.GenerateFromPassword([]byte(*body.Password), s.passwordCost)
		if err != nil {
			return err
		}
		hashString := string(hash)
		newHash = &hashString
	}

	var updated *user
	ctx := r.Context()
	if newHash != nil {
		ctx = withSessionWrite(ctx)
	}
	err := s.inTxPlanned(ctx, txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if newHash != nil {
			if err := s.checkPasswordChange(r, tx, me, body.CurrentPassword, *body.Password); err != nil {
				return err
			}
		}
		var err error
		updated, err = scanUser(tx.QueryRow(r.Context(),
			`UPDATE users SET name = coalesce($2, name), theme = coalesce($3, theme),
			        avatar_color = coalesce($4, avatar_color), password_hash = coalesce($5, password_hash),
			        must_change_password = must_change_password AND $5::text IS NULL,
			        color_theme = coalesce($6, color_theme), use_board_themes = coalesce($7, use_board_themes),
			        show_board_backgrounds = coalesce($8, show_board_backgrounds)
			 WHERE id = $1 RETURNING `+userColumns,
			me.ID, body.Name, body.Theme, body.AvatarColor, newHash, body.ColorTheme, body.UseBoardThemes, body.ShowBoardBackgrounds))
		if err != nil || newHash == nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM password_resets WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
		// A changed password logs out every other device; the current session stays.
		secret, ok := sessionSecretOf(r)
		if !ok {
			return errUnauthorized
		}
		if _, err = tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id = $1 AND NOT `+secretMatches("$2"),
			me.ID, hashToken(secret)); err != nil {
			return err
		}
		// The password just changed, so the window of the old one ends.
		if _, err = tx.Exec(r.Context(), `UPDATE sessions SET sudo_until = NULL WHERE `+secretMatches("$1"), hashToken(secret)); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditPasswordChanged, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"other_sessions_revoked": true},
		})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// checkPasswordChange runs inside the update's transaction with the user row locked, so an admin's
// password reset or deactivation cannot slip in between the checks and the update. The session
// must still exist: the reset deletes it.
func (s *Server) checkPasswordChange(r *http.Request, tx pgx.Tx, me *user, currentPassword, newPassword string) error {
	userID := me.ID
	var currentHash string
	err := tx.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1 AND NOT deactivated`,
		userID).Scan(&currentHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	hasLiveSession, err := hasSession(r, tx, userID)
	if err != nil {
		return err
	}
	if !hasLiveSession {
		return errUnauthorized
	}
	if currentHash == noPasswordHash {
		// An account that signs in through a provider has no password to confirm. Its first
		// password needs a fresh sign-in at the provider (sudo mode) instead: the session alone
		// must not be enough to turn a stolen cookie into a lasting password login.
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
	} else if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(currentPassword)) != nil {
		return newError(http.StatusForbidden, "current password is wrong")
	}
	if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(newPassword)) == nil {
		return badRequest("the new password must differ from the current one")
	}
	return nil
}

// passwordChecksPerUserPerHour caps, per account, the requests that verify the current password
// (the password change, sudo mode), so that a stolen session cannot guess it.
const passwordChecksPerUserPerHour = 10

var errTooManyPasswordChecks = newError(http.StatusTooManyRequests, "too many password attempts, try again later")

// takePasswordCheck counts one verification of the current password against the account's limit.
func (s *Server) takePasswordCheck(userID string) error {
	if !s.passwordChecks.allow(userID, 1) {
		return errTooManyPasswordChecks
	}
	return nil
}

// userSearchResult is a user as found by the search; a bot also names its owner, so that bots
// with the same name can be told apart before somebody adds the wrong one.
type userSearchResult struct {
	user
	BotOwner     string `json:"bot_owner" doc:"For a bot, whose it is: the owner's name and email, the name of one of your teams, or \"a team\"."`
	BotOwnerKind string `json:"bot_owner_kind" enum:",you,person,your_team,team" doc:"For a bot, the kind of owner as it concerns the caller."`
	// Bot is set for a bot: whose it is, to show it with its owner's avatar.
	Bot *botBadge `json:"bot"`
}

func (s *Server) searchUsers(w http.ResponseWriter, r *http.Request, _ *user) error {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	found := []userSearchResult{}
	if query != "" {
		rows, err := s.db.Query(r.Context(),
			`SELECT `+userColumns+`, `+botOwnerColumns("users.", "$3::uuid", true)+` FROM users
			 WHERE NOT deactivated AND (name ILIKE '%' || $1 || '%' OR email ILIKE '%' || $1 || '%')
			 ORDER BY lower(name) LIMIT $2`, escapeLike(query), userSearchLimit, viewerOf(r.Context()))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u userSearchResult
			err := rows.Scan(append(u.scanTargets(), &u.BotOwnerKind, &u.BotOwner)...)
			if err != nil {
				return err
			}
			found = append(found, u)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	err := attachBotBadges(r.Context(), s.db, viewerOf(r.Context()), found, func(u *userSearchResult) (string, **botBadge) {
		return u.ID, &u.Bot
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, found)
	return nil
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
	u, err := scanUser(s.db.QueryRow(r.Context(),
		`SELECT `+userColumns+` FROM users
		 WHERE NOT deactivated AND id = (SELECT user_id FROM sessions WHERE `+secretMatches("$1")+` AND expires_at > now())`,
		secretHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return authResult{}, nil
	}
	return authResult{user: u, sessionSecretHash: secretHash}, err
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

// hasSession tells whether the request's session cookie is a live session of the user.
func hasSession(r *http.Request, q querier, userID string) (bool, error) {
	secret, ok := sessionSecretOf(r)
	if !ok {
		return false, nil
	}
	var found bool
	err := q.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM sessions WHERE `+secretMatches("$1")+` AND user_id = $2 AND expires_at > now())`,
		hashToken(secret), userID).Scan(&found)
	return found, err
}

// stillAuthenticated is the check open event streams repeat on every ping, in case a revocation
// event was missed. A database error does not end the stream.
func (s *Server) stillAuthenticated(r *http.Request) bool {
	auth, err := s.authenticate(r)
	return !errors.Is(err, errUnauthorized) && (err != nil || auth.user != nil)
}

// execer is satisfied by both the pool and a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// expiredSessionsPerLogin bounds how many expired sessions a login deletes.
const expiredSessionsPerLogin = 100

// createSession stores a new session for the user and returns its secret and expiry.
func createSession(ctx context.Context, db execer, userID string) (token string, expires time.Time, err error) {
	token, err = newToken()
	if err != nil {
		return "", time.Time{}, err
	}
	expires = time.Now().Add(sessionTTL)
	// A bounded batch that skips sessions a request holds locked, so a login never waits for one.
	if _, err := db.Exec(ctx, `DELETE FROM sessions WHERE token_hash IN
		(SELECT token_hash FROM sessions WHERE expires_at < now() LIMIT $1 FOR UPDATE SKIP LOCKED)`, expiredSessionsPerLogin); err != nil {
		return "", time.Time{}, err
	}
	if _, err := db.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		hashToken(token), userID, expires); err != nil {
		return "", time.Time{}, err
	}
	_, err = db.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, userID)
	return token, expires, err
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID string) error {
	token, expires, err := createSession(r.Context(), s.db, userID)
	if err != nil {
		return err
	}
	s.setSessionCookie(w, token, expires)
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

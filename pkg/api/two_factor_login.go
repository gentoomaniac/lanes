package api

import (
	"context"
	"crypto/cipher"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/mail/templates"
	"github.com/gentoomaniac/lanes/pkg/totp"
)

// The second step of the password login, see "Two-step verification" in docs/design.md. After a
// right password an account with two-step on gets a challenge instead of a session: a row in
// login_challenges and the cookie lanes_2fa that holds its secret. POST /api/auth/two-factor
// trades the challenge and a code for the session.

const (
	twoFactorCookie = "lanes_2fa"
	// twoFactorCookiePath keeps the cookie off every other route.
	twoFactorCookiePath = "/api/auth/two-factor"

	challengeLifetime = 5 * time.Minute
	// maxWrongCodesPerChallenge ends the challenge; the password is needed again.
	maxWrongCodesPerChallenge = 5
	// maxLiveChallenges is how many pending second steps an account has at most. At the cap the
	// oldest makes room only when it is at least challengeEvictableAge old or had a wrong code,
	// so that someone who knows the password cannot keep evicting the owner's pending login.
	maxLiveChallenges      = 5
	challengeEvictableAge  = 60 * time.Second
	expiredChallengesBatch = 100

	// twoFactorDay is the window of the daily cap of wrong codes.
	twoFactorDay = 24 * time.Hour
	// maxCodeChars is the longest code once spaces and hyphens are removed.
	maxCodeChars = 32
)

var (
	errSignInAgain = &apiError{status: http.StatusUnauthorized, message: "sign in again", code: "sign_in_again"}
	errWrongCode   = &apiError{status: http.StatusUnauthorized, message: "wrong code", code: "wrong_code"}
	// errChallengeSpent is the answer to the last wrong code of a challenge.
	errChallengeSpent = &apiError{status: http.StatusUnauthorized, message: "wrong code, sign in again", code: "sign_in_again"}
	errCodeUsed       = &apiError{status: http.StatusUnauthorized, message: "that code was already used", code: "code_used"}
	errCodeRequired   = badRequest("enter a code")
	errCodeTooLong    = badRequest("that code is too long")
)

// twoFactorRequired is the answer of a password login that needs the second step.
type twoFactorRequired struct {
	TwoFactorRequired bool `json:"two_factor_required"`
}

type twoFactorLoginRequest struct {
	// Code is a code of the authenticator app or a recovery code.
	Code string `json:"code"`
}

// twoFactorLoginAnswer is the logged-in user. RecoveryCodesLeft is set when a recovery code was
// used.
type twoFactorLoginAnswer struct {
	user
	RecoveryCodesLeft *int `json:"recovery_codes_left,omitempty"`
}

func (s *Server) registerTwoFactorLoginRoutes() {
	s.routeOpen("POST /api/auth/two-factor", s.verifyTwoFactorLogin)
}

// limitRefusal names the limit that refused a second-step request and whose key it was, so that
// the audit log can summarise it.
type limitRefusal struct {
	limit, key string
}

// twoFactorIsOn tells whether the user has two-step on: an enrolment in progress does not count.
// It reads under the user lock of the caller, so the decision "challenge or session" cannot race
// a turn-off or a turn-on.
func twoFactorIsOn(ctx context.Context, q querier, userID string) (bool, error) {
	var isOn bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL)`, userID).Scan(&isOn)
	return isOn, err
}

// deleteLoginChallenges ends the pending second steps of the user. Everything that changes what a
// password login proves (a new password, a deactivation, signing out) calls it under the user's
// lock, so that a half-finished login cannot outlive it.
func deleteLoginChallenges(ctx context.Context, db execer, userID string) error {
	_, err := db.Exec(ctx, `DELETE FROM login_challenges WHERE user_id = $1`, userID)
	return err
}

// deleteExpiredLoginChallenges is the hourly sweep of the second steps nobody finished, in bounded
// batches that skip rows a request holds locked, and returns how many it deleted. Reading ignores
// expired rows anyway; this bounds how long their user ids stay.
func (s *Server) deleteExpiredLoginChallenges(ctx context.Context) (int64, error) {
	var total int64
	for {
		tag, err := s.db.Exec(ctx,
			`DELETE FROM login_challenges WHERE cookie_hash IN
			 (SELECT cookie_hash FROM login_challenges WHERE expires_at <= now() LIMIT $1 FOR UPDATE SKIP LOCKED)`,
			sessionSweepBatch)
		total += tag.RowsAffected()
		if err != nil || tag.RowsAffected() < sessionSweepBatch {
			return total, err
		}
	}
}

// startLoginChallenge is what a right password of an account with two-step on does instead of
// creating a session. The caller holds the user's lock. Starts are limited on their own and the
// limit is never refunded: the right password refunds the password attempt, so nothing else
// would count them.
func (s *Server) startLoginChallenge(ctx context.Context, tx pgx.Tx, userID, ip string, outcome *loginOutcome) error {
	// A transaction that runs again must not count the start twice.
	if !outcome.startsReserved {
		if err := s.reserveChallengeStart(userID, ip, outcome); err != nil {
			return err
		}
		outcome.startsReserved = true
	}

	if _, err := tx.Exec(ctx,
		`DELETE FROM login_challenges WHERE cookie_hash IN
		 (SELECT cookie_hash FROM login_challenges WHERE expires_at <= now() LIMIT $1 FOR UPDATE SKIP LOCKED)`,
		expiredChallengesBatch); err != nil {
		return err
	}
	var live int
	var oldest []byte
	var isEvictable bool
	var waitSeconds float64
	err := tx.QueryRow(ctx,
		`SELECT count(*) OVER (), cookie_hash, attempts > 0 OR created_at <= now() - make_interval(secs => $2),
		        greatest(0, extract(epoch FROM created_at + make_interval(secs => $2) - now()))::float8
		 FROM login_challenges WHERE user_id = $1 AND expires_at > now()
		 ORDER BY created_at, cookie_hash LIMIT 1`,
		userID, challengeEvictableAge.Seconds()).Scan(&live, &oldest, &isEvictable, &waitSeconds)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if live >= maxLiveChallenges {
		if !isEvictable {
			outcome.startRefusal = &limitRefusal{limit: "live_challenges", key: userID}
			refusal := tooManyAttempts(time.Duration(waitSeconds * float64(time.Second)))
			refusal.message = "Try again shortly."
			return refusal
		}
		if _, err := tx.Exec(ctx, `DELETE FROM login_challenges WHERE cookie_hash = $1`, oldest); err != nil {
			return err
		}
	}

	token, err := newToken()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO login_challenges (cookie_hash, user_id, expires_at) VALUES ($1, $2, now() + make_interval(secs => $3))`,
		hashToken(token), userID, challengeLifetime.Seconds())
	outcome.challengeToken = token
	return err
}

// reserveChallengeStart counts a start against the account and the client address. A refusal
// leaves nothing reserved.
func (s *Server) reserveChallengeStart(userID, ip string, outcome *loginOutcome) error {
	account, isAllowed, retryAfter := s.twoFactorStartsByAccount.reserve(userID)
	if !isAllowed {
		outcome.startRefusal = &limitRefusal{limit: "starts_account", key: userID}
		return tooManyAttempts(retryAfter)
	}
	address := addressBucket(ip)
	_, isAllowed, retryAfter = s.twoFactorStartsByAddress.reserve(address)
	if !isAllowed {
		s.twoFactorStartsByAccount.refund(account)
		outcome.startRefusal = &limitRefusal{limit: "starts_address", key: address}
		return tooManyAttempts(retryAfter)
	}
	return nil
}

// setTwoFactorCookie sends the secret of a challenge to the browser; an empty token removes the
// cookie. It is never in a response body.
func (s *Server) setTwoFactorCookie(w http.ResponseWriter, token string) {
	cookie := &http.Cookie{
		Name:     twoFactorCookie,
		Value:    token,
		Path:     twoFactorCookiePath,
		MaxAge:   int(challengeLifetime.Seconds()),
		HttpOnly: true,
		Secure:   s.cfg.SecureCookies(),
		SameSite: http.SameSiteStrictMode,
	}
	if token == "" {
		cookie.MaxAge = -1
	}
	http.SetCookie(w, cookie)
}

// codeAttempt is what a second-step request reserved in the limits of wrong codes. Only a right
// code, or a request the server could not finish, gives it back.
type codeAttempt struct {
	address, account, daily reservation
	hasAccount              bool
}

func (s *Server) refundCodeAttempt(a codeAttempt) {
	s.twoFactorWrongByAddress.refund(a.address)
	if a.hasAccount {
		s.twoFactorWrongByAccount.refund(a.account)
		s.twoFactorWrongDaily.refund(a.daily)
	}
}

// reserveCodeAddress counts the request against its client address. It is the one limit that runs
// before any work: the account is known only after the challenge is read.
func (s *Server) reserveCodeAddress(ip string) (codeAttempt, error) {
	address := addressBucket(ip)
	reserved, isAllowed, retryAfter := s.twoFactorWrongByAddress.reserve(address)
	if !isAllowed {
		return codeAttempt{}, tooManyAttempts(retryAfter)
	}
	if !reserved.isTracked() {
		s.throttleLog.warnLimiterFull("two-step address")
	}
	return codeAttempt{address: reserved}, nil
}

// reserveCodeAccount counts the attempt against the account, for the window and the day. It runs
// right after the unlocked read of the challenge and before the check, so that parallel guesses
// cannot slip under the limits. A refusal leaves nothing of the attempt reserved.
func (s *Server) reserveCodeAccount(attempt *codeAttempt, userID string) (limit string, err error) {
	account, isAllowed, retryAfter := s.twoFactorWrongByAccount.reserve(userID)
	if !isAllowed {
		s.twoFactorWrongByAddress.refund(attempt.address)
		return "account", tooManyAttempts(retryAfter)
	}
	daily, isAllowed, retryAfter := s.twoFactorWrongDaily.reserve(userID)
	if !isAllowed {
		s.twoFactorWrongByAddress.refund(attempt.address)
		s.twoFactorWrongByAccount.refund(account)
		return "daily", tooManyAttempts(retryAfter)
	}
	attempt.account, attempt.daily, attempt.hasAccount = account, daily, true
	return "", nil
}

// secondStepResult is what checkSecondStep reports. A refusal is no error of the transaction:
// the wrong code that was counted and the challenge that was deleted must commit.
type secondStepResult struct {
	answer  twoFactorLoginAnswer
	session newSession
	// refusal is the answer when the code did not log the person in. reason is its label in the
	// metrics, isGuess says a code was tried (a wrong one, or one used before), endsChallenge
	// that the challenge is gone and isFirstGuess that it was the first guess at the challenge,
	// which the owner of the account is told about.
	refusal       *apiError
	reason        string
	isGuess       bool
	endsChallenge bool
	isFirstGuess  bool
}

// verifyTwoFactorLogin is POST /api/auth/two-factor: the code of the second login step.
func (s *Server) verifyTwoFactorLogin(w http.ResponseWriter, r *http.Request, _ *user) error {
	// The generic authentication would let a valid bearer token through an open route; a token is
	// no way to pass a login step.
	if r.Header.Get("Authorization") != "" {
		s.metrics.twoFactorRefused("bearer_token")
		return errSignInAgain
	}
	ip := s.clientIP(r)
	origin := s.sessionOriginOf(r, authMethodPassword)
	attempt, err := s.reserveCodeAddress(ip)
	if err != nil {
		s.metrics.twoFactorRefused("throttled")
		s.auditTwoFactorThrottled(r.Context(), limitRefusal{limit: "address", key: addressBucket(ip)}, "")
		return err
	}
	// Only a guess stays counted: a right code, a request that was no guess and a server failure
	// give the attempt back.
	countsAsGuess := true
	defer func() {
		if !countsAsGuess {
			s.refundCodeAttempt(attempt)
		}
	}()
	var body twoFactorLoginRequest
	if err := readJSON(r, &body); err != nil {
		countsAsGuess = false
		return err
	}
	code, err := normalizeCode(body.Code)
	if err != nil {
		countsAsGuess = false
		return err
	}
	cookie, err := r.Cookie(twoFactorCookie)
	if err != nil || !isTokenShaped(cookie.Value) {
		s.metrics.twoFactorRefused("no_challenge")
		return errSignInAgain
	}
	challengeHash := hashToken(cookie.Value)

	// The challenge is read without a lock to learn whose it is, as resetPassword does with its
	// token: the user lock has to come first.
	var userID string
	err = s.db.QueryRow(r.Context(), `SELECT user_id FROM login_challenges WHERE cookie_hash = $1 AND expires_at > now()`,
		challengeHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		s.metrics.twoFactorRefused("no_challenge")
		s.setTwoFactorCookie(w, "")
		return errSignInAgain
	}
	if err != nil {
		countsAsGuess = false
		return err
	}
	if limit, err := s.reserveCodeAccount(&attempt, userID); err != nil {
		s.metrics.twoFactorRefused("throttled")
		s.auditTwoFactorThrottled(r.Context(), limitRefusal{limit: limit, key: userID}, userID)
		if limit == "daily" {
			s.mailTwoFactorNotice(userID, templates.TwoFactorNotice{Event: templates.TwoFactorSecondStepFailed, Device: origin.device, Address: origin.ip})
		}
		return err
	}

	// The cipher is loaded before the transaction opens: reading its key inside one would hold a
	// connection while asking the pool for another.
	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		countsAsGuess = false
		return err
	}
	var result secondStepResult
	origin.passedSecondFactor = true
	err = s.inTxPlanned(withoutAuthentication(r.Context()), txPlan{Users: rowLocks{userID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		result = secondStepResult{}
		return s.checkSecondStep(r.Context(), tx, secondStepRequest{
			challengeHash: challengeHash, userID: userID, code: code, aead: aead, origin: origin,
		}, &result)
	})
	if err != nil {
		countsAsGuess = false
		return err
	}

	if result.refusal != nil {
		s.metrics.twoFactorRefused(result.reason)
		if result.isGuess {
			s.metrics.loginRan("password", "failure")
			s.auditTwoFactorRefusal(r.Context(), auditEntry{
				Kind: auditTwoFactorFailed, TargetType: auditTargetUser, TargetID: userID,
				Details: map[string]any{"reason": result.reason},
			}, "")
		}
		if result.isFirstGuess {
			s.mailTwoFactorNotice(userID, templates.TwoFactorNotice{Event: templates.TwoFactorSecondStepFailed, Device: origin.device, Address: origin.ip})
		}
		if result.endsChallenge {
			s.setTwoFactorCookie(w, "")
		}
		return result.refusal
	}
	countsAsGuess = false
	if left := result.answer.RecoveryCodesLeft; left != nil {
		s.mailTwoFactorNotice(userID, templates.TwoFactorNotice{
			Event: templates.TwoFactorRecoveryCodeUsed, Device: origin.device, Address: origin.ip, RecoveryCodesLeft: *left,
		})
	}
	s.metrics.loginRan("password", "success")
	s.setTwoFactorCookie(w, "")
	s.setSessionCookie(w, result.session.token, result.session.expires)
	writeJSON(w, http.StatusOK, result.answer)
	return nil
}

// normalizeCode removes the spaces and hyphens of a typed code and upper-cases it (recovery codes
// are base32).
func normalizeCode(typed string) (string, error) {
	code := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(typed))
	if code == "" {
		return "", errCodeRequired
	}
	if len(code) > maxCodeChars {
		return "", errCodeTooLong
	}
	return code, nil
}

// isTOTPCode tells a code of the authenticator app (six digits) from a recovery code.
func isTOTPCode(code string) bool {
	if len(code) != totp.Digits {
		return false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

type secondStepRequest struct {
	challengeHash []byte
	userID, code  string
	aead          cipher.AEAD
	origin        sessionOrigin
}

// checkSecondStep runs under the user's lock, in the lock order users, challenge,
// user_two_factor, then the session insert. It checks the code and, when it is right, trades the
// challenge for a session.
func (s *Server) checkSecondStep(ctx context.Context, tx pgx.Tx, req secondStepRequest, result *secondStepResult) error {
	var isDeactivated bool
	err := tx.QueryRow(ctx, `SELECT deactivated FROM users WHERE id = $1`, req.userID).Scan(&isDeactivated)
	if errors.Is(err, pgx.ErrNoRows) {
		return setRefusal(result, errSignInAgain, "no_challenge", false)
	}
	if err != nil {
		return err
	}
	if isDeactivated {
		return newError(http.StatusForbidden, "this account is deactivated")
	}

	var attempts int
	err = tx.QueryRow(ctx,
		`SELECT attempts FROM login_challenges WHERE cookie_hash = $1 AND user_id = $2 AND expires_at > now() FOR UPDATE`,
		req.challengeHash, req.userID).Scan(&attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return setRefusal(result, errSignInAgain, "no_challenge", true)
	}
	if err != nil {
		return err
	}
	var sealedSecret []byte
	var lastUsedStep int64
	err = tx.QueryRow(ctx,
		`SELECT secret, last_used_step FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL FOR UPDATE`,
		req.userID).Scan(&sealedSecret, &lastUsedStep)
	if errors.Is(err, pgx.ErrNoRows) {
		// Turned off since the password: it fails closed, and the person signs in again.
		if _, err := tx.Exec(ctx, `DELETE FROM login_challenges WHERE cookie_hash = $1`, req.challengeHash); err != nil {
			return err
		}
		return setRefusal(result, errSignInAgain, "factor_off", true)
	}
	if err != nil {
		return err
	}

	secondFactor, refusal, err := s.checkCode(ctx, tx, req, sealedSecret, lastUsedStep)
	if err != nil {
		return err
	}
	if refusal != nil {
		return s.countWrongCode(ctx, tx, req.challengeHash, refusal, result)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM login_challenges WHERE cookie_hash = $1`, req.challengeHash); err != nil {
		return err
	}
	result.session, err = createSession(ctx, tx, req.userID, req.origin)
	if err != nil {
		return err
	}
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, req.userID))
	if err != nil {
		return err
	}
	result.answer.user = *u
	details := map[string]any{"method": "password", "second_factor": secondFactor}
	if secondFactor == "recovery" {
		var left int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM two_factor_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, req.userID).Scan(&left)
		if err != nil {
			return err
		}
		result.answer.RecoveryCodesLeft = &left
		details["recovery_codes_left"] = left
	}
	return recordAudit(ctx, tx, auditEntry{
		ActorID: req.userID, Kind: auditLogin, TargetType: auditTargetUser, TargetID: req.userID, Details: details,
	})
}

// checkCode checks a code against the secret or the recovery codes of the user and spends it.
// It returns the kind of code that was right ("totp" or "recovery") or the refusal. The caller
// holds the rows of the user and of user_two_factor.
//
// Six digits are a code of the app, anything else is tried as a recovery code. An app code does
// the same work whether it is wrong or not: all three steps around now are computed and compared
// in constant time (totp.Verify). A recovery code is found by the hash of a random value, which
// reveals nothing a database lookup of a session token would not.
func (s *Server) checkCode(ctx context.Context, tx pgx.Tx, req secondStepRequest, sealedSecret []byte, lastUsedStep int64) (secondFactor string, refusal *apiError, err error) {
	if !isTOTPCode(req.code) {
		spent, err := tx.Exec(ctx,
			`UPDATE two_factor_recovery_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`,
			req.userID, hashToken(req.code))
		if err != nil {
			return "", nil, err
		}
		if spent.RowsAffected() == 0 {
			return "", errWrongCode, nil
		}
		return "recovery", nil, nil
	}

	secret, err := openTwoFactorSecret(req.aead, req.userID, sealedSecret)
	if err != nil {
		return "", nil, err
	}
	step, isRight := totp.Verify(secret, req.code, s.now())
	if !isRight {
		return "", errWrongCode, nil
	}
	// Only a later step than the last accepted one counts, so a code seen over a shoulder cannot be
	// used again within its window. Checked and stored under the row lock of user_two_factor.
	if step <= lastUsedStep {
		return "", errCodeUsed, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE user_two_factor SET last_used_step = $2 WHERE user_id = $1`, req.userID, step); err != nil {
		return "", nil, err
	}
	return "totp", nil, nil
}

// countWrongCode raises the attempts of the challenge and deletes it at the limit. The request
// fails, the count must not: the caller returns nil from the transaction.
func (s *Server) countWrongCode(ctx context.Context, tx pgx.Tx, challengeHash []byte, refusal *apiError, result *secondStepResult) error {
	var attempts int
	err := tx.QueryRow(ctx, `UPDATE login_challenges SET attempts = attempts + 1 WHERE cookie_hash = $1 RETURNING attempts`,
		challengeHash).Scan(&attempts)
	if err != nil {
		return err
	}
	result.refusal, result.isGuess, result.isFirstGuess = refusal, true, attempts == 1
	result.reason = "wrong_code"
	if refusal == errCodeUsed {
		result.reason = "code_used"
	}
	if attempts >= maxWrongCodesPerChallenge {
		if _, err := tx.Exec(ctx, `DELETE FROM login_challenges WHERE cookie_hash = $1`, challengeHash); err != nil {
			return err
		}
		result.refusal, result.endsChallenge = errChallengeSpent, true
	}
	return nil
}

// setRefusal records a refusal that is no guess and ends the transaction without an error.
func setRefusal(result *secondStepResult, refusal *apiError, reason string, endsChallenge bool) error {
	result.refusal, result.reason, result.endsChallenge = refusal, reason, endsChallenge
	return nil
}

// auditTwoFactorThrottled summarises a throttled request in the audit log: one row per limit key
// and window, whoever sends how many. userID is empty for the limit of the client address, which
// is hit before the account is known.
func (s *Server) auditTwoFactorThrottled(ctx context.Context, refusal limitRefusal, userID string) {
	s.auditTwoFactorRefusal(ctx, auditEntry{
		Kind: auditTwoFactorFailed, TargetType: targetTypeOf(userID, auditTargetUser), TargetID: userID,
		Details: map[string]any{"reason": "throttled", "limit": refusal.limit},
	}, refusal.limit+":"+refusal.key)
}

// refusalAudit keeps the audit rows of refused second steps bounded, whatever an attacker sends:
// at most one row per key and window (the same refusal repeated), at most refusalRowsPerMinute
// rows in all, and when that is spent one summary row per minute that says how many were left
// out. A request with no live challenge writes no row at all (see verifyTwoFactorLogin).
type refusalAudit struct {
	perKey  *rateLimiter
	budget  *rateLimiter
	summary *rateLimiter
	dropped atomic.Int64
}

const refusalRowsPerMinute = 20

func newRefusalAudit(window time.Duration) *refusalAudit {
	return &refusalAudit{
		perKey:  newKeepingRateLimiter(1, window),
		budget:  newRateLimiter(refusalRowsPerMinute, time.Minute),
		summary: newRateLimiter(1, time.Minute),
	}
}

// admit says whether a row for the key may be written (an empty key is never deduplicated) and
// how many rows the budget has dropped since the last summary, when it is time for one.
func (a *refusalAudit) admit(key string) (mayWrite bool, droppedToReport int64) {
	if key != "" && !a.perKey.allow(key, 1) {
		return false, 0
	}
	if a.budget.allow("", 1) {
		return true, 0
	}
	a.dropped.Add(1)
	if a.summary.allow("", 1) {
		return false, a.dropped.Swap(0)
	}
	return false, 0
}

// auditTwoFactorRefusal writes the row of a refused second step within the budget of
// refusalAudit; dedupeKey is empty for rows that are bounded by something else (the wrong codes,
// by the live challenges).
func (s *Server) auditTwoFactorRefusal(ctx context.Context, e auditEntry, dedupeKey string) {
	mayWrite, dropped := s.twoFactorAudit.admit(dedupeKey)
	if dropped > 0 {
		s.auditRefusal(ctx, auditEntry{Kind: auditTwoFactorFailed, Details: map[string]any{"reason": "budget_exceeded", "dropped": dropped}})
	}
	if mayWrite {
		s.auditRefusal(ctx, e)
	}
}

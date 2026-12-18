package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
)

const (
	// throttleLogLinesPerMinute caps the throttle events logged in total, whoever causes them.
	throttleLogLinesPerMinute = 20
	// emailHashLogLength is how much of the email hash a log line shows: enough to tell accounts
	// apart, too little to look the address up.
	emailHashLogLength = 12
)

// dummyPasswordHash is compared with the password of a login for an unknown email, so that the
// answer takes as long as for a wrong password and does not tell whether the account exists.
// It is a bcrypt hash of a random string at bcrypt.DefaultCost.
const dummyPasswordHash = "$2a$10$RjhtD96HHzsTKqgm1.EU8.sAJYkzg1ElUwdXf3D6Mvv/VbzsFf642"

// passwordMatches checks a login password against the stored hash. An account without a password
// (noPasswordHash, signs in through a provider) is compared with the dummy hash like an unknown
// email, so that the answer does not take less time and tell it from one; it never matches.
func passwordMatches(passwordHash, password string) bool {
	if passwordHash == noPasswordHash {
		_ = bcrypt.CompareHashAndPassword([]byte(dummyPasswordHash), []byte(password))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) == nil
}

// accountKey is what the login limits count an email by: a hash, so that the memory per key is
// fixed and the log can name the account without revealing the address.
func accountKey(email string) string {
	sum := sha256.Sum256([]byte(normalizeEmail(email)))
	return hex.EncodeToString(sum[:])
}

// loginAttempt is what a login reserved in the limits.
type loginAttempt struct {
	address, account reservation
	accountLimiter   *rateLimiter
	// throttledBy names the limit (address or account) that refused the attempt, and
	// isNewThrottle tells whether the refusal is the first of its key in the window, which is
	// the one that goes to the log and the audit log.
	throttledBy   string
	isNewThrottle bool
}

// reserveLoginAddress and reserveLoginAccount count a login against its client address and its
// account, and refuse it when either has used up its failed logins. The attempt is counted
// before the password is checked, so concurrent guesses cannot all slip under the limit;
// refundLoginAttempt gives it back when the password was right.
//
// The address is reserved before the request body is read: a client that sends its JSON
// slowly, or not at all, has used its attempt already and cannot hold handlers for free.
//
// The account is counted after the user lookup and before bcrypt, in one of two limiters: a
// real account in loginByAccount, whose keys only real accounts can create, so no flood of
// made-up emails can fill it; an email without an account in loginByUnknownEmail, which can fill
// up, and then new made-up emails go uncounted. Nothing is lost by that: there is no password to
// guess for them. Both limiters have the same limit, window and answer, so the 429 does not tell
// the two apart.
//
// A throttled address stops at the first step, before the lookup: a client that is over its
// limit cannot churn made-up emails through the account limiters.
func (s *Server) reserveLoginAddress(ip string) (loginAttempt, error) {
	var attempt loginAttempt
	var isAllowed bool
	var retryAfter time.Duration
	attempt.address, isAllowed, retryAfter = s.loginByAddress.reserve(addressBucket(ip))
	if !isAllowed {
		return attempt, s.throttleLogin(&attempt, "address", addressBucket(ip), "", ip, retryAfter)
	}
	return attempt, nil
}

// reserveLoginAccount is the second half of the attempt, once the email is known; see
// reserveLoginAddress for the first. When the account is throttled the address reservation is
// given back, like it was never taken.
func (s *Server) reserveLoginAccount(attempt *loginAttempt, account, ip string, accountExists func() (bool, error)) error {
	exists, err := accountExists()
	if err != nil {
		s.loginByAddress.refund(attempt.address)
		return err
	}
	attempt.accountLimiter = s.loginByUnknownEmail
	if exists {
		attempt.accountLimiter = s.loginByAccount
	}
	var isAllowed bool
	var retryAfter time.Duration
	attempt.account, isAllowed, retryAfter = attempt.accountLimiter.reserve(account)
	if !isAllowed {
		s.loginByAddress.refund(attempt.address)
		return s.throttleLogin(attempt, "account", account, account, ip, retryAfter)
	}
	if !attempt.address.isTracked() {
		s.throttleLog.warnLimiterFull("login address")
	}
	if !attempt.account.isTracked() {
		s.throttleLog.warnLimiterFull("login unknown email")
	}
	return nil
}

func (s *Server) refundLoginAttempt(attempt loginAttempt) {
	s.loginByAddress.refund(attempt.address)
	if attempt.accountLimiter != nil { // the attempt may end before the account was counted
		attempt.accountLimiter.refund(attempt.account)
	}
}

// throttleLogin logs the event and builds the 429. limitKey is the key of the limit that was hit.
func (s *Server) throttleLogin(attempt *loginAttempt, limit, limitKey, account, ip string, retryAfter time.Duration) error {
	attempt.throttledBy = limit
	attempt.isNewThrottle = s.throttleLog.log(limit, limitKey, account, ip)
	return tooManyAttempts(retryAfter)
}

// tooManyAttempts is the 429 of a login limit, which says when to try again.
func tooManyAttempts(retryAfter time.Duration) *apiError {
	minutes := max(int(math.Ceil(retryAfter.Minutes())), 1)
	unit := "minutes"
	if minutes == 1 {
		unit = "minute"
	}
	err := newError(http.StatusTooManyRequests, fmt.Sprintf("Too many attempts. Try again in %d %s.", minutes, unit))
	err.retryAfter = retryAfter
	return err
}

// emailLocks serialise the logins of one email. A wrong password for an existing account waits
// on the row lock of the user (login locks it), a made-up email has no row; without these locks
// concurrent requests would take longer for the first than for the second and tell them apart.
// The locks are striped, one per value of the first byte of the account key, so their number
// is fixed; two emails on one stripe merely wait for each other.
type emailLocks [256]chan struct{}

func newEmailLocks() *emailLocks {
	var locks emailLocks
	for i := range locks {
		locks[i] = make(chan struct{}, 1)
	}
	return &locks
}

func (l *emailLocks) acquire(ctx context.Context, account string, wait time.Duration) (release func(), err error) {
	stripe, err := strconv.ParseUint(account[:2], 16, 8)
	if err != nil {
		return nil, err
	}
	return acquireSlot(ctx, l[stripe], wait)
}

// throttleLogger logs throttled logins without letting an attacker flood the log: one line per
// limit key and window, at most throttleLogLinesPerMinute lines in all, and once a minute one
// line that says how many were left out.
type throttleLogger struct {
	logger     zerolog.Logger
	perKey     *rateLimiter
	total      *rateLimiter
	summary    *rateLimiter
	suppressed atomic.Int64
	// fullWarnings limits the "limiter is full" warning to one per limiter and minute.
	fullWarnings *rateLimiter
}

func newThrottleLogger(logger zerolog.Logger, window time.Duration) *throttleLogger {
	return &throttleLogger{
		logger:  logger,
		perKey:  newKeepingRateLimiter(1, window),
		total:   newRateLimiter(throttleLogLinesPerMinute, time.Minute),
		summary: newRateLimiter(1, time.Minute),

		fullWarnings: newRateLimiter(1, time.Minute),
	}
}

// warnLimiterFull says that a limiter is full of live keys, so that new keys go uncounted. It is
// the sign of a flood of made-up emails or addresses, and the limit of those keys is off.
func (t *throttleLogger) warnLimiterFull(name string) {
	if t.fullWarnings.allow(name, 1) {
		t.logger.Warn().Str("limiter", name).Msg("rate limiter is full of live keys, new keys are not counted")
	}
}

// log returns whether it logged the event, so that the caller can keep the same rhythm.
func (t *throttleLogger) log(limit, limitKey, account, ip string) bool {
	if !t.perKey.allow(limit+limitKey, 1) {
		return false
	}
	if !t.total.allow("", 1) {
		t.suppressed.Add(1)
		if t.summary.allow("", 1) {
			t.logger.Warn().Int64("suppressed", t.suppressed.Swap(0)).Msg("more login throttle events not logged")
		}
		return false
	}
	event := t.logger.Warn().Str("limit", limit).Str("ip", ip)
	if account != "" { // an address is throttled before the email is read
		event = event.Str("email_hash", account[:emailHashLogLength])
	}
	event.Msg("login throttled")
	return true
}

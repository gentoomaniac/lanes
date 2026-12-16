package api

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
)

func TestDummyPasswordHashCostsAsMuchAsARealOne(t *testing.T) {
	t.Parallel()
	cost, err := bcrypt.Cost([]byte(dummyPasswordHash))
	if err != nil || cost != bcrypt.DefaultCost {
		t.Errorf("cost %d, error %v, want %d", cost, err, bcrypt.DefaultCost)
	}
}

func TestAddressBucket(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"203.0.113.7":          "203.0.113.7",
		"2001:db8:1:2::1":      "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::9": "2001:db8:1:2::/64",
		"2001:db8:1:3::1":      "2001:db8:1:3::/64",
		"not an address":       "not an address",
	}
	for ip, want := range tests {
		if got := addressBucket(ip); got != want {
			t.Errorf("addressBucket(%q) = %q, want %q", ip, got, want)
		}
	}
}

func newLoginTestServer() *Server {
	lim := defaultLimits()
	lim.LoginFailuresPerAddress = 2
	return &Server{
		loginByAddress: newKeepingRateLimiter(lim.LoginFailuresPerAddress, lim.LoginWindow),
		loginByAccount: newKeepingRateLimiter(lim.LoginFailuresPerAccount, lim.LoginWindow),
		throttleLog:    newThrottleLogger(zerolog.Nop(), lim.LoginWindow),
	}
}

// A client over its address limit must not be able to churn made-up emails through the account
// limiter: the account is not even looked at.
func TestThrottledAddressDoesNotTouchTheAccountLimiter(t *testing.T) {
	t.Parallel()
	s := newLoginTestServer()
	for i := range 2 {
		if _, err := s.takeLoginAttempt(accountKey(fmt.Sprint("a", i)), "203.0.113.7"); err != nil {
			t.Fatal(err)
		}
	}
	accounts := len(s.loginByAccount.hits)
	for i := range 100 {
		if _, err := s.takeLoginAttempt(accountKey(fmt.Sprint("churn", i)), "203.0.113.7"); err == nil {
			t.Fatal("a throttled address got through")
		}
	}
	if got := len(s.loginByAccount.hits); got != accounts {
		t.Errorf("account limiter holds %d keys, want %d", got, accounts)
	}
}

// Filling the limiters with made-up emails and addresses must not lock out everyone else.
func TestFullLimitersDoNotBlockAFreshLogin(t *testing.T) {
	t.Parallel()
	s := newLoginTestServer()
	s.loginByAddress = newKeepingRateLimiter(30, time.Hour)
	for i := range rateLimiterMaxKeys {
		s.loginByAddress.allow(fmt.Sprint("address", i), 1)
		s.loginByAccount.allow(fmt.Sprint("account", i), 1)
	}
	attempt, err := s.takeLoginAttempt(accountKey("fresh@example.com"), "203.0.113.7")
	if err != nil {
		t.Fatalf("fresh login refused: %v", err)
	}
	s.refundLoginAttempt(attempt)
	if len(s.loginByAddress.hits) != rateLimiterMaxKeys || len(s.loginByAccount.hits) != rateLimiterMaxKeys {
		t.Error("a live key was evicted")
	}
}

func TestRefusedAccountGivesTheAddressAttemptBack(t *testing.T) {
	t.Parallel()
	s := newLoginTestServer()
	s.loginByAccount = newKeepingRateLimiter(1, time.Hour)
	account := accountKey("a@example.com")
	if _, err := s.takeLoginAttempt(account, "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.takeLoginAttempt(account, "203.0.113.7"); err == nil {
		t.Fatal("second attempt on the account got through")
	}
	if got := len(s.loginByAddress.hits["203.0.113.7"]); got != 1 {
		t.Errorf("address holds %d attempts, want 1", got)
	}
}

func TestEmailLocksSerialiseOneEmailOnly(t *testing.T) {
	t.Parallel()
	locks := newEmailLocks()
	first, other := accountKey("a@example.com"), accountKey("b@example.com")
	if first[:2] == other[:2] {
		t.Fatal("the test emails share a stripe")
	}
	release, err := locks.acquire(t.Context(), first, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := locks.acquire(t.Context(), first, 10*time.Millisecond); !errors.Is(err, errHashingBusy) {
		t.Errorf("second login of the same email: %v, want busy", err)
	}
	releaseOther, err := locks.acquire(t.Context(), other, time.Second)
	if err != nil {
		t.Errorf("login of another email: %v", err)
	} else {
		releaseOther()
	}
	release()
}

func TestThrottleLogLinesAreBounded(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	logger := newThrottleLogger(zerolog.New(&out), time.Hour)
	account := accountKey("a@example.com")

	for range 50 {
		logger.log("account", account, account, "203.0.113.7")
	}
	if lines := strings.Count(out.String(), "\n"); lines != 1 {
		t.Errorf("%d lines for one key, want 1", lines)
	}

	out.Reset()
	for i := range 200 {
		other := accountKey(fmt.Sprint(i))
		logger.log("account", other, other, "203.0.113.7")
	}
	// The budget minus the line above, and one summary line that says lines were left out.
	if lines := strings.Count(out.String(), "\n"); lines != throttleLogLinesPerMinute-1+1 {
		t.Errorf("%d lines for many keys, want %d", lines, throttleLogLinesPerMinute)
	}
	if !strings.Contains(out.String(), "not logged") {
		t.Error("no summary line")
	}
	if strings.Contains(out.String(), "a@example.com") {
		t.Error("the email is in the log")
	}
}

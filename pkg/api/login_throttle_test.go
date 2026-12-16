package api_test

import (
	"net/http"
	"net/netip"
	"strconv"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// tryLogin posts a login and returns the status, the error message and the Retry-After header.
func tryLogin(c *client, email, password string) (status int, message, retryAfter string) {
	c.t.Helper()
	var out obj
	status, resp := c.send("POST", "/api/auth/login", obj{"email": email, "password": password}, true, &out)
	message, _ = out["error"].(string)
	return status, message, resp.Header.Get("Retry-After")
}

func TestLoginIsThrottledPerAccount(t *testing.T) {
	t.Parallel()
	e := newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) { l.LoginFailuresPerAccount = 3 }))
	e.register("ada")
	e.register("bob")
	browser := e.newClient()

	for range 3 {
		if status, _, _ := tryLogin(browser, "ada@example.com", "wrong-password"); status != http.StatusUnauthorized {
			t.Fatalf("wrong password: status %d", status)
		}
	}
	// Even the right password waits: the limit protects the account from a guesser who is lucky.
	status, message, retryAfter := tryLogin(browser, "ada@example.com", "password-ada")
	if status != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", status)
	}
	if message != "Too many attempts. Try again in 15 minutes." {
		t.Errorf("message %q", message)
	}
	if seconds, err := strconv.Atoi(retryAfter); err != nil || seconds <= 14*60 || seconds > 15*60 {
		t.Errorf("Retry-After %q, want about 900 seconds", retryAfter)
	}
	if status, _, _ := tryLogin(browser, "BOB@example.com", "password-bob"); status != http.StatusOK {
		t.Errorf("other account: status %d, want 200", status)
	}
}

func TestLoginIsThrottledPerClientAddress(t *testing.T) {
	t.Parallel()
	e := newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) { l.LoginFailuresPerAddress = 3 }))
	e.register("ada")
	browser := e.newClient()

	// Spread over accounts, so that only the address limit can stop the guesser.
	for i := range 3 {
		if status, _, _ := tryLogin(browser, path("guess%d@example.com", i), "wrong-password"); status != http.StatusUnauthorized {
			t.Fatalf("guess %d: status %d", i, status)
		}
	}
	status, _, retryAfter := tryLogin(browser, "ada@example.com", "password-ada")
	if status != http.StatusTooManyRequests || retryAfter == "" {
		t.Errorf("status %d, Retry-After %q, want 429 with a Retry-After", status, retryAfter)
	}
}

func TestSuccessfulLoginsDoNotCountNorResetTheAddressCount(t *testing.T) {
	t.Parallel()
	e := newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) {
		l.LoginFailuresPerAddress = 3
		l.LoginFailuresPerAccount = 3
	}))
	e.register("ada")
	browser := e.newClient()

	for range 5 {
		if status, _, _ := tryLogin(browser, "ada@example.com", "password-ada"); status != http.StatusOK {
			t.Fatalf("login: status %d, want 200", status)
		}
	}
	tryLogin(browser, "guess1@example.com", "wrong-password")
	tryLogin(browser, "guess2@example.com", "wrong-password")
	if status, _, _ := tryLogin(browser, "ada@example.com", "password-ada"); status != http.StatusOK {
		t.Fatalf("login after two failures: status %d, want 200", status)
	}
	tryLogin(browser, "guess3@example.com", "wrong-password")
	if status, _, _ := tryLogin(browser, "ada@example.com", "password-ada"); status != http.StatusTooManyRequests {
		t.Errorf("a login in between reset the address count: status %d, want 429", status)
	}
}

func TestLoginDoesNotRevealWhetherAnAccountExists(t *testing.T) {
	t.Parallel()
	e := newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) { l.LoginFailuresPerAccount = 1 }))
	e.register("ada")
	browser := e.newClient()

	// The first wrong password is answered 401 and the next one 429, for both emails alike.
	for attempt, want := range []struct {
		status        int
		message       string
		isRetryHeader bool
	}{
		{http.StatusUnauthorized, "wrong email or password", false},
		{http.StatusTooManyRequests, "Too many attempts. Try again in 15 minutes.", true},
	} {
		for _, email := range []string{"ada@example.com", "nobody@example.com"} {
			status, message, retryAfter := tryLogin(browser, email, "wrong-password")
			if status != want.status || message != want.message || (retryAfter != "") != want.isRetryHeader {
				t.Errorf("%s, attempt %d: %d %q Retry-After %q", email, attempt+1, status, message, retryAfter)
			}
		}
	}
}

// A flood of made-up emails fills the limiter of unknown emails; the account's own limit holds,
// and the 429 for it is the same as for a made-up email that is at its limit.
func TestFloodOfMadeUpEmailsDoesNotUnthrottleARealAccount(t *testing.T) {
	t.Parallel()
	e := newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) {
		l.LoginFailuresPerAccount = 3
		l.LoginFailuresPerAddress = 100
		l.LoginUnknownEmailKeys = 2
	}))
	e.register("ada")
	browser := e.newClient()

	for i := range 6 {
		tryLogin(browser, path("flood%d@example.com", i), "wrong-password")
	}
	for range 3 {
		if status, _, _ := tryLogin(browser, "ada@example.com", "wrong-password"); status != http.StatusUnauthorized {
			t.Fatalf("wrong password: status %d", status)
		}
	}
	realStatus, realMessage, realRetry := tryLogin(browser, "ada@example.com", "password-ada")
	for range 3 {
		tryLogin(browser, "flood0@example.com", "wrong-password")
	}
	unknownStatus, unknownMessage, unknownRetry := tryLogin(browser, "flood0@example.com", "wrong-password")
	if realStatus != http.StatusTooManyRequests {
		t.Fatalf("real account after a flood: status %d, want 429", realStatus)
	}
	if realStatus != unknownStatus || realMessage != unknownMessage || (realRetry == "") != (unknownRetry == "") {
		t.Errorf("real: %d %q %q, unknown: %d %q %q", realStatus, realMessage, realRetry, unknownStatus, unknownMessage, unknownRetry)
	}
}

func TestLoginLimitsAreCountedPerClientBehindAProxy(t *testing.T) {
	t.Parallel()
	cfg := openRegistration
	cfg.TrustedProxies = config.TrustedProxies{netip.MustParsePrefix("127.0.0.1/32")}
	e := newEnvWithLimits(t, cfg, limitsOf(func(l *api.Limits) { l.LoginFailuresPerAddress = 2 }))
	first, second, sameNetwork := e.newClient(), e.newClient(), e.newClient()
	first.forwardedFor, second.forwardedFor, sameNetwork.forwardedFor = "203.0.113.1", "203.0.113.2", "2001:db8:1:2::1"

	tryLogin(first, "a@example.com", "wrong-password")
	tryLogin(first, "b@example.com", "wrong-password")
	if status, _, _ := tryLogin(first, "c@example.com", "wrong-password"); status != http.StatusTooManyRequests {
		t.Errorf("first client: status %d, want 429", status)
	}
	if status, _, _ := tryLogin(second, "c@example.com", "wrong-password"); status != http.StatusUnauthorized {
		t.Errorf("second client: status %d, want 401", status)
	}
	// A made-up first entry does not give the first client a fresh budget.
	first.forwardedFor = "198.51.100.9, 203.0.113.1"
	if status, _, _ := tryLogin(first, "d@example.com", "wrong-password"); status != http.StatusTooManyRequests {
		t.Errorf("first client with a made-up entry: status %d, want 429", status)
	}

	// Two addresses of one IPv6 /64 share a budget.
	tryLogin(sameNetwork, "a@example.com", "wrong-password")
	sameNetwork.forwardedFor = "2001:db8:1:2:ffff::9"
	tryLogin(sameNetwork, "b@example.com", "wrong-password")
	sameNetwork.forwardedFor = "2001:db8:1:2::77"
	if status, _, _ := tryLogin(sameNetwork, "c@example.com", "wrong-password"); status != http.StatusTooManyRequests {
		t.Errorf("third address of the /64: status %d, want 429", status)
	}
}

// A password reset proves the owner's access, so it ends a lockout from failed logins.
func TestPasswordResetClearsTheLoginLockout(t *testing.T) {
	t.Parallel()
	m := newMailEnvOn(t, newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) { l.LoginFailuresPerAccount = 2 })))
	m.register("bob")
	token := m.requestResetToken("bob@example.com")

	browser := m.newClient()
	for range 2 {
		tryLogin(browser, "bob@example.com", "wrong-password")
	}
	if status, _, _ := tryLogin(browser, "bob@example.com", "password-bob"); status != http.StatusTooManyRequests {
		t.Fatalf("locked out: status %d, want 429", status)
	}

	m.reset(http.StatusNoContent, token, "a-brand-new-password")
	if status, _, _ := tryLogin(browser, "bob@example.com", "a-brand-new-password"); status != http.StatusOK {
		t.Errorf("after the reset: status %d, want 200", status)
	}
}
